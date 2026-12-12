package security

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testSessionID(t *testing.T) SessionID {
	t.Helper()

	id, err := NewSessionID()
	if err != nil {
		t.Fatal(err)
	}

	return id
}

func TestSessionIDGeneration(t *testing.T) {
	seen := make(map[SessionID]bool)

	for i := 0; i < 1000; i++ {
		id := testSessionID(t)

		if id == (SessionID{}) {
			t.Fatal("zero session ID generated")
		}

		if seen[id] {
			t.Fatal("duplicate session ID generated")
		}

		seen[id] = true

		if len(id.String()) != 64 {
			t.Fatal("incorrect session ID length")
		}

		parsed, err := ParseSessionID(id.String())
		if err != nil {
			t.Fatal(err)
		}

		if parsed != id {
			t.Fatal("session ID round-trip mismatch")
		}
	}
}

func TestInvalidSessionIDs(t *testing.T) {
	cases := []string{
		"",
		"123",
		strings.Repeat("z", 64),
		strings.Repeat("0", 64),
		strings.Repeat("a", 65),
	}

	for _, value := range cases {
		_, err := ParseSessionID(value)

		if !errors.Is(err, ErrInvalidSessionID) {
			t.Fatal("invalid session ID accepted")
		}
	}
}

func TestReplayDetection(t *testing.T) {
	cache, err := NewReplayCache(16, time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	id := testSessionID(t)

	if err := cache.Accept(id); err != nil {
		t.Fatal(err)
	}

	if !errors.Is(
		cache.Accept(id),
		ErrReplayDetected,
	) {
		t.Fatal("replayed session accepted")
	}

	if cache.Count() != 1 {
		t.Fatal("incorrect cache count")
	}

	if !errors.Is(
		cache.Accept(SessionID{}),
		ErrInvalidSessionID,
	) {
		t.Fatal("zero session ID accepted")
	}
}

func TestReplayExpiration(t *testing.T) {
	now := time.Now()

	cache, err := newReplayCache(
		4,
		time.Minute,
		func() time.Time { return now },
	)
	if err != nil {
		t.Fatal(err)
	}

	id := testSessionID(t)

	if err := cache.Accept(id); err != nil {
		t.Fatal(err)
	}

	now = now.Add(59 * time.Second)

	if !errors.Is(
		cache.Accept(id),
		ErrReplayDetected,
	) {
		t.Fatal("replay accepted before expiration")
	}

	now = now.Add(time.Second)

	if removed := cache.PurgeExpired(); removed != 1 {
		t.Fatalf("expected one expired entry, got %d", removed)
	}

	if cache.Count() != 0 {
		t.Fatal("expired entry was retained")
	}

	if err := cache.Accept(id); err != nil {
		t.Fatal("expired identifier could not be registered")
	}
}

func TestReplayCapacity(t *testing.T) {
	now := time.Now()

	cache, err := newReplayCache(
		2,
		time.Minute,
		func() time.Time { return now },
	)
	if err != nil {
		t.Fatal(err)
	}

	first := testSessionID(t)
	second := testSessionID(t)
	third := testSessionID(t)

	if err := cache.Accept(first); err != nil {
		t.Fatal(err)
	}

	if err := cache.Accept(second); err != nil {
		t.Fatal(err)
	}

	if !errors.Is(
		cache.Accept(third),
		ErrReplayCacheFull,
	) {
		t.Fatal("capacity limit not enforced")
	}

	if !errors.Is(
		cache.Accept(first),
		ErrReplayDetected,
	) {
		t.Fatal("active replay record was evicted")
	}

	if cache.Count() != 2 {
		t.Fatal("capacity exceeded")
	}

	now = now.Add(time.Minute)

	if err := cache.Accept(third); err != nil {
		t.Fatal("expired capacity not recovered")
	}

	if cache.Count() != 1 {
		t.Fatal("expired entries were not removed")
	}
}

func TestReplayConcurrentDuplicate(t *testing.T) {
	cache, err := NewReplayCache(
		DefaultReplayCapacity,
		DefaultReplayTTL,
	)
	if err != nil {
		t.Fatal(err)
	}

	id := testSessionID(t)

	var accepted atomic.Int32
	var rejected atomic.Int32
	var unexpected atomic.Int32

	var wg sync.WaitGroup

	for i := 0; i < 128; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			err := cache.Accept(id)

			switch {
			case err == nil:
				accepted.Add(1)

			case errors.Is(err, ErrReplayDetected):
				rejected.Add(1)

			default:
				unexpected.Add(1)
			}
		}()
	}

	wg.Wait()

	if accepted.Load() != 1 ||
		rejected.Load() != 127 ||
		unexpected.Load() != 0 {
		t.Fatalf(
			"accepted=%d rejected=%d unexpected=%d",
			accepted.Load(),
			rejected.Load(),
			unexpected.Load(),
		)
	}

	t.Log("128 concurrent attempts: 1 accepted, 127 rejected")
}

func TestReplayConcurrentUnique(t *testing.T) {
	cache, err := NewReplayCache(
		256,
		time.Minute,
	)
	if err != nil {
		t.Fatal(err)
	}

	ids := make([]SessionID, 256)

	for i := range ids {
		ids[i] = testSessionID(t)
	}

	var wg sync.WaitGroup
	var failed atomic.Int32

	for _, id := range ids {
		wg.Add(1)

		go func(value SessionID) {
			defer wg.Done()

			if err := cache.Accept(value); err != nil {
				failed.Add(1)
			}
		}(id)
	}

	wg.Wait()

	if failed.Load() != 0 || cache.Count() != 256 {
		t.Fatal("concurrent unique sessions failed")
	}
}

func TestInvalidReplayConfiguration(t *testing.T) {
	cases := []struct {
		capacity int
		ttl      time.Duration
	}{
		{0, time.Minute},
		{-1, time.Minute},
		{MaxReplayCapacity + 1, time.Minute},
		{1, 0},
		{1, -time.Second},
		{1, MaxReplayTTL + time.Second},
	}

	for _, tc := range cases {
		if _, err := NewReplayCache(
			tc.capacity,
			tc.ttl,
		); err == nil {
			t.Fatal("invalid configuration accepted")
		}
	}

	if _, err := newReplayCache(
		1, time.Minute, nil,
	); err == nil {
		t.Fatal("nil clock accepted")
	}
}

func TestUnavailableReplayCache(t *testing.T) {
	id := testSessionID(t)

	var missing *ReplayCache
	var empty ReplayCache

	for _, cache := range []*ReplayCache{
		missing,
		&empty,
	} {
		if !errors.Is(
			cache.Accept(id),
			ErrReplayCacheUnavailable,
		) {
			t.Fatal("uninitialized cache accepted session")
		}

		if cache.Count() != 0 {
			t.Fatal("unexpected cache count")
		}

		if cache.PurgeExpired() != 0 {
			t.Fatal("unexpected purge count")
		}
	}
}

func BenchmarkReplayDuplicate(b *testing.B) {
	cache, err := NewReplayCache(
		DefaultReplayCapacity,
		DefaultReplayTTL,
	)
	if err != nil {
		b.Fatal(err)
	}

	id, err := NewSessionID()
	if err != nil {
		b.Fatal(err)
	}

	if err := cache.Accept(id); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if !errors.Is(
			cache.Accept(id),
			ErrReplayDetected,
		) {
			b.Fatal("duplicate accepted")
		}
	}
}
