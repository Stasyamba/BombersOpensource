package session

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/Stasyamba/BombersOpensource/server/internal/identity"
	"github.com/Stasyamba/BombersOpensource/server/internal/identity/nickname"
	profilestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/profile"
	sessionstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/session"
)

type externalProfileReader interface {
	ResolveExternal(context.Context, identity.External) (profilestore.NicknameResolution, error)
}

// LoginExternal admits a key already verified by a configured authority. The
// display suggestion is only used to name a new profile, never to identify it.
func (m *Manager) LoginExternal(ctx context.Context, key identity.External, display string, priorToken []byte) (LoginResult, error) {
	reader, ok := m.profileReader.(externalProfileReader)
	if !ok || !key.Valid() {
		return LoginResult{}, ErrNotReady
	}
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()
	if err := ctx.Err(); err != nil {
		return LoginResult{}, err
	}
	m.mu.Lock()
	owner, _, err := m.admissionLocked()
	if err != nil {
		m.mu.Unlock()
		return LoginResult{}, err
	}
	if len(priorToken) != 0 {
		_, _, state, resumeErr := m.resumeStateLocked(sha256.Sum256(priorToken))
		if resumeErr == nil {
			sameAccount := state.external != nil && *state.external == key
			m.mu.Unlock()
			if !sameAccount {
				return LoginResult{}, ErrSessionActive
			}
			return m.ResumeActivity(ctx, priorToken)
		}
		if !errors.Is(resumeErr, ErrExpired) {
			m.mu.Unlock()
			return LoginResult{}, resumeErr
		}
	}
	m.mu.Unlock()

	name, _ := nickname.Normalize(display)
	for range 3 {
		resolved, err := reader.ResolveExternal(ctx, key)
		if err != nil {
			return LoginResult{}, fmt.Errorf("resolve verified account: %w", err)
		}
		var material loginMaterial
		if resolved.Found {
			if !resolved.ExternalOnly || resolved.Profile.IsBot {
				return LoginResult{}, ErrExternalAccount
			}
			if resolved.Active {
				return LoginResult{}, ErrSessionActive
			}
			material, err = m.createKnownLogin(ctx, owner, resolved.Profile.Nickname, resolved.Profile, &key)
		} else {
			material, err = m.createFirstLogin(ctx, owner, name, &key)
			if errors.Is(err, sessionstore.ErrExternalBound) || errors.Is(err, sessionstore.ErrNicknameTaken) {
				name = nickname.Normalized{}
				continue
			}
		}
		if err != nil {
			return LoginResult{}, err
		}
		return m.finishLogin(owner, material)
	}
	return LoginResult{}, ErrNotReady
}

func loginRequestHash(name nickname.Normalized, sessionID, profileID string, external *identity.External) [sha256.Size]byte {
	if external == nil {
		return sha256.Sum256([]byte(loginHashDomain + name.Key + "\n" + sessionID))
	}
	return sha256.Sum256([]byte("session:external-login:v1\x00" + external.Provider + "\x00" +
		external.Subject + "\x00" + name.Key + "\x00" + profileID + "\x00" + sessionID))
}
