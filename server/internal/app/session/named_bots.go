package session

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/Stasyamba/BombersOpensource/server/internal/botpool"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/identity/nickname"
	domain "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	sessionstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/session"
)

// ProvisionNamedBots only creates missing manifest slots. In particular it
// never adopts legacy nickname matches or resets an existing profile's starter.
func (m *Manager) ProvisionNamedBots(ctx context.Context, levels []catalog.Level) ([]domain.Snapshot, error) {
	entries, err := botpool.Load()
	if err != nil {
		return nil, err
	}
	slots, ok := m.profileReader.(interface {
		ResolveBotSlot(context.Context, int) (domain.Snapshot, bool, error)
	})
	if !ok {
		return nil, ErrInvalidConfig
	}
	owner := m.ownership.Snapshot()
	if !owner.ValidAt(m.clock.Now()) {
		return nil, ErrNotReady
	}
	result := make([]domain.Snapshot, 0, len(entries))
	for _, e := range entries {
		name, err := nickname.Normalize(e.Name)
		if err != nil {
			return nil, err
		}
		existing, found, err := slots.ResolveBotSlot(ctx, e.Slot)
		if err != nil {
			return nil, err
		}
		if found {
			if !existing.IsBot || existing.BotSlot == nil || int(*existing.BotSlot) != e.Slot || existing.Nickname.Key != name.Key {
				return nil, fmt.Errorf("bot manifest slot %d conflicts", e.Slot)
			}
			result = append(result, existing)
			continue
		}
		collision, err := m.profileReader.ResolveNickname(ctx, name.Key)
		if err != nil {
			return nil, err
		}
		if collision.Found {
			return nil, fmt.Errorf("bot manifest nickname conflicts at slot %d", e.Slot)
		}
		starter := m.starter
		character, color := e.Appearance()
		starter.SelectedCharacter = character
		if e.Level != starter.Level {
			found := false
			for _, l := range levels {
				if l.Number == e.Level {
					starter.Level = l.Number
					starter.Experience = l.RequiredXP
					found = true
					break
				}
			}
			if !found {
				return nil, ErrInvalidConfig
			}
		}
		profileID, err := m.ids.NewID()
		if err != nil {
			return nil, err
		}
		sessionID, err := m.ids.NewID()
		if err != nil {
			return nil, err
		}
		token, err := m.newToken()
		if err != nil {
			return nil, err
		}
		hash := sha256.Sum256([]byte(loginHashDomain + name.Key + "\n" + sessionID))
		receipt, err := m.durable.FirstLogin(ctx, sessionstore.FirstLoginInput{
			OperationKey: loginOperationPrefix + sessionID, RequestHash: hash[:], Kind: loginOperationKind,
			ExpectedGeneration: owner.Generation, ProfileID: profileID, SessionID: sessionID,
			Nickname: name, TokenHash: sha256.Sum256(token), Generation: owner.Generation,
			Starter: starter, IsBot: true, BotSlot: e.Slot, BotStarterColor: color,
		})
		// A failed/unknown COMMIT stops bootstrap. The next startup resolves the
		// durable slot first, including when that commit actually succeeded.
		if err != nil {
			return nil, fmt.Errorf("provision manifest slot %d: %w", e.Slot, err)
		}
		if !receipt.Profile.IsBot || receipt.Profile.BotSlot == nil || int(*receipt.Profile.BotSlot) != e.Slot || receipt.Profile.Nickname.Key != name.Key {
			return nil, ErrBotAccount
		}
		result = append(result, receipt.Profile)
	}
	return result, nil
}
