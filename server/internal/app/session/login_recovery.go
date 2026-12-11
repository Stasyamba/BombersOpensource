package session

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	sessionstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/session"
	"github.com/jackc/pgx/v5"
)

const loginRecoveryTimeout = 2 * time.Second

type loginAttempt struct {
	key        sessionstore.LoginOutcomeKey
	generation int64
	replay     func(context.Context) error
}

func loginOutcomeKey(operationKey, profileID, sessionID string) sessionstore.LoginOutcomeKey {
	return sessionstore.LoginOutcomeKey{OperationKey: operationKey, ProfileID: profileID, SessionID: sessionID}
}

// confirmLogin runs under lifecycleMu. Resolve an unknown COMMIT even when its
// HTTP request is gone. Expire retries work that outlasts the bounded check.
func (m *Manager) confirmLogin(ctx context.Context, attempt loginAttempt, err error) error {
	if err != nil && !errors.Is(err, operation.ErrOutcomeUnknown) {
		return admissionError(err)
	}
	if err == nil && ctx.Err() == nil {
		return nil
	}
	recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), loginRecoveryTimeout)
	defer cancel()
	if err != nil {
		committed, resolved, resolveErr := m.resolveLogin(recovery, attempt)
		if !resolved {
			m.deferLogin(attempt)
		}
		if !committed {
			return admissionError(resolveErr)
		}
	}
	if err := ctx.Err(); err != nil {
		if closeErr := m.closeUnclaimedLogin(recovery, attempt); closeErr != nil {
			m.deferLogin(attempt)
		}
		return err
	}
	return nil
}

func (m *Manager) deferLogin(attempt loginAttempt) {
	if m.pendingLogins == nil {
		m.pendingLogins = make(map[string]loginAttempt)
	}
	m.pendingLogins[attempt.key.SessionID] = attempt
}

// A missing receipt is ambiguous while the original COMMIT may be in flight.
// Replay the exact write to serialize at D03's unique operation key, then read
// once more in case the replay raced the original before observing its receipt.
func (m *Manager) resolveLogin(ctx context.Context, attempt loginAttempt) (committed, resolved bool, err error) {
	err = m.durable.ResolveLogin(ctx, attempt.key)
	if err == nil {
		return true, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return false, false, errors.Join(operation.ErrOutcomeUnknown, err)
	}
	replayErr := attempt.replay(ctx)
	if replayErr == nil {
		return true, true, nil
	}
	err = m.durable.ResolveLogin(ctx, attempt.key)
	if err == nil {
		return true, true, nil
	}
	if errors.Is(err, pgx.ErrNoRows) && (errors.Is(replayErr, sessionstore.ErrActive) ||
		errors.Is(replayErr, sessionstore.ErrNicknameTaken) || errors.Is(replayErr, sessionstore.ErrExternalBound) ||
		errors.Is(replayErr, operation.ErrInvalidEffect) || errors.Is(replayErr, sessionstore.ErrExternalAccount)) {
		return false, true, replayErr
	}
	return false, false, errors.Join(operation.ErrOutcomeUnknown, replayErr, err)
}

func (m *Manager) closeUnclaimedLogin(ctx context.Context, attempt loginAttempt) error {
	key := attempt.key
	hash := sha256.Sum256([]byte("s01-timeout/v1\n" + key.SessionID))
	_, err := m.durable.Timeout(ctx, sessionstore.TimeoutInput{
		OperationKey: "session:timeout:" + key.SessionID, RequestHash: hash[:], Kind: timeoutOperationKind,
		ExpectedGeneration: attempt.generation, SessionID: key.SessionID, ProfileID: key.ProfileID,
	})
	return err
}

// Any login left here returned without a usable token. Reconciliation resolves
// the original creation before ending that exact durable session.
func (m *Manager) reconcileLogins(ctx context.Context) error {
	if len(m.pendingLogins) == 0 {
		return nil
	}
	m.mu.Lock()
	fence, _, err := m.admissionLocked()
	m.mu.Unlock()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, loginRecoveryTimeout)
	defer cancel()
	for id, attempt := range m.pendingLogins {
		if attempt.generation != fence.Generation {
			delete(m.pendingLogins, id) // the new generation owns durable recovery
			continue
		}
		committed, resolved, err := m.resolveLogin(ctx, attempt)
		if committed {
			err = m.closeUnclaimedLogin(ctx, attempt)
			resolved = err == nil
		}
		if resolved {
			delete(m.pendingLogins, id)
		} else if ctx.Err() != nil {
			return err
		}
	}
	return nil
}
