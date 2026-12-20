package auth

import (
	"fmt"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

const (
	// DefaultCeremonyTTL is the default lifetime of a WebAuthn ceremony.
	DefaultCeremonyTTL = 5 * time.Minute
	ceremonyIDBytes    = 32
)

type ceremonyPurpose string

const (
	purposeRegister   ceremonyPurpose = "register"
	purposeLogin      ceremonyPurpose = "login"
	purposeAddPasskey ceremonyPurpose = "add_passkey"
)

type ceremony struct {
	ID          string
	Purpose     ceremonyPurpose
	AuthorID    string
	DisplayName string
	SessionData *webauthn.SessionData
	ExpiresAt   time.Time
}

type ceremonyStore struct {
	mu    sync.Mutex
	items map[string]*ceremony
	ttl   time.Duration
	now   func() time.Time
}

func newCeremonyStore(ttl time.Duration, now func() time.Time) *ceremonyStore {
	if now == nil {
		now = time.Now
	}
	return &ceremonyStore{
		items: make(map[string]*ceremony),
		ttl:   ttl,
		now:   now,
	}
}

func (cs *ceremonyStore) put(purpose ceremonyPurpose, authorID, displayName string, data *webauthn.SessionData) (string, error) {
	if data == nil {
		return "", fmt.Errorf("ceremony session data is nil")
	}
	id, err := randomToken(ceremonyIDBytes)
	if err != nil {
		return "", fmt.Errorf("generate ceremony id: %w", err)
	}
	now := cs.now()
	c := &ceremony{
		ID:          id,
		Purpose:     purpose,
		AuthorID:    authorID,
		DisplayName: displayName,
		SessionData: data,
		ExpiresAt:   now.Add(cs.ttl),
	}
	cs.mu.Lock()
	cs.cleanupLocked(now)
	cs.items[id] = c
	cs.mu.Unlock()
	return id, nil
}

// take consumes a ceremony. The entry is removed even when the purpose does not
// match or the ceremony has expired, guaranteeing one-time use.
func (cs *ceremonyStore) take(id string, purpose ceremonyPurpose) (*ceremony, error) {
	if id == "" {
		return nil, ErrCeremonyInvalid
	}
	cs.mu.Lock()
	defer cs.mu.Unlock()
	now := cs.now()
	c, ok := cs.items[id]
	if !ok {
		cs.cleanupLocked(now)
		return nil, ErrCeremonyInvalid
	}
	delete(cs.items, id)
	if !now.Before(c.ExpiresAt) {
		return nil, ErrCeremonyInvalid
	}
	if c.Purpose != purpose {
		return nil, ErrCeremonyPurpose
	}
	cs.cleanupLocked(now)
	return c, nil
}

func (cs *ceremonyStore) cleanupLocked(now time.Time) {
	for id, c := range cs.items {
		if !now.Before(c.ExpiresAt) {
			delete(cs.items, id)
		}
	}
}

func (cs *ceremonyStore) count() int {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return len(cs.items)
}
