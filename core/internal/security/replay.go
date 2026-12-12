package security

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	SessionIDSize         = 32
	DefaultReplayCapacity = 4096
	MaxReplayCapacity     = 65536
	DefaultReplayTTL      = 5 * time.Minute
	MaxReplayTTL          = time.Hour
)

var (
	ErrReplayDetected         = errors.New("replay detected")
	ErrReplayCacheFull        = errors.New("replay cache full")
	ErrInvalidSessionID       = errors.New("invalid session ID")
	ErrReplayCacheUnavailable = errors.New("replay cache unavailable")
)

type SessionID [SessionIDSize]byte

func NewSessionID() (SessionID, error) {
	var id SessionID

	for {
		if _, err := rand.Read(id[:]); err != nil {
			return SessionID{}, err
		}

		if id != (SessionID{}) {
			return id, nil
		}
	}
}

func (id SessionID) String() string {
	return hex.EncodeToString(id[:])
}

func ParseSessionID(value string) (SessionID, error) {
	var id SessionID

	if len(value) != SessionIDSize*2 {
		return id, ErrInvalidSessionID
	}

	decoded, err := hex.DecodeString(value)
	if err != nil {
		return id, ErrInvalidSessionID
	}

	copy(id[:], decoded)

	if id == (SessionID{}) {
		return SessionID{}, ErrInvalidSessionID
	}

	return id, nil
}

type ReplayCache struct {
	mu          sync.Mutex
	entries     map[SessionID]time.Time
	capacity    int
	ttl         time.Duration
	now         func() time.Time
	nextCleanup time.Time
}

func NewReplayCache(
	capacity int,
	ttl time.Duration,
) (*ReplayCache, error) {
	return newReplayCache(capacity, ttl, time.Now)
}

func newReplayCache(
	capacity int,
	ttl time.Duration,
	now func() time.Time,
) (*ReplayCache, error) {
	if capacity < 1 || capacity > MaxReplayCapacity {
		return nil, fmt.Errorf("invalid replay cache capacity")
	}

	if ttl <= 0 || ttl > MaxReplayTTL {
		return nil, fmt.Errorf("invalid replay cache TTL")
	}

	if now == nil {
		return nil, fmt.Errorf("clock required")
	}

	return &ReplayCache{
		entries:  make(map[SessionID]time.Time),
		capacity: capacity,
		ttl:      ttl,
		now:      now,
	}, nil
}

func (c *ReplayCache) purgeExpiredLocked(now time.Time) int {
	removed := 0

	for id, expires := range c.entries {
		if !now.Before(expires) {
			delete(c.entries, id)
			removed++
		}
	}

	interval := c.ttl / 4

	if interval < time.Nanosecond {
		interval = time.Nanosecond
	}

	if interval > 30*time.Second {
		interval = 30 * time.Second
	}

	c.nextCleanup = now.Add(interval)

	return removed
}

func (c *ReplayCache) Accept(id SessionID) error {
	if c == nil {
		return ErrReplayCacheUnavailable
	}

	if id == (SessionID{}) {
		return ErrInvalidSessionID
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.entries == nil || c.now == nil {
		return ErrReplayCacheUnavailable
	}

	now := c.now()

	if expires, exists := c.entries[id]; exists {
		if now.Before(expires) {
			return ErrReplayDetected
		}

		delete(c.entries, id)
	}

	if !now.Before(c.nextCleanup) {
		c.purgeExpiredLocked(now)
	}

	if len(c.entries) >= c.capacity {
		c.purgeExpiredLocked(now)
	}

	if len(c.entries) >= c.capacity {
		return ErrReplayCacheFull
	}

	c.entries[id] = now.Add(c.ttl)

	return nil
}

func (c *ReplayCache) PurgeExpired() int {
	if c == nil {
		return 0
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.now == nil {
		return 0
	}

	return c.purgeExpiredLocked(c.now())
}

func (c *ReplayCache) Count() int {
	if c == nil {
		return 0
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.now == nil {
		return 0
	}

	c.purgeExpiredLocked(c.now())

	return len(c.entries)
}
