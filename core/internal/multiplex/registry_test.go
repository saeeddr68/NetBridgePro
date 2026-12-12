package multiplex

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestRegistryCapacity(t *testing.T) {
	r, err := NewStreamRegistry(128)
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	var accepted atomic.Int32

	for i := 0; i < 512; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			_, err := r.Allocate()

			if err == nil {
				accepted.Add(1)
			} else if err != ErrStreamLimit {
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}

	wg.Wait()

	if accepted.Load() != 128 || r.Count() != 128 {
		t.Fatal("stream capacity violation")
	}

	if r.Available() != 0 {
		t.Fatal("incorrect available capacity")
	}

	t.Log("128 accepted, 384 rejected")
}

func TestRegistryNoLocalIDReuse(t *testing.T) {
	r, err := NewStreamRegistry(1)
	if err != nil {
		t.Fatal(err)
	}

	first, err := r.Allocate()
	if err != nil {
		t.Fatal(err)
	}

	if !r.Remove(first) {
		t.Fatal("remove failed")
	}

	second, err := r.Allocate()
	if err != nil {
		t.Fatal(err)
	}

	if second <= first {
		t.Fatal("stream ID reused")
	}
}

func TestRegistryRemoteIDReuse(t *testing.T) {
	r, err := NewStreamRegistry(128)
	if err != nil {
		t.Fatal(err)
	}

	if err := r.Register(10); err != nil {
		t.Fatal(err)
	}

	if err := r.Register(10); err != ErrStreamExists {
		t.Fatal("duplicate ID accepted")
	}

	r.Remove(10)

	if err := r.Register(10); err != ErrStreamExists {
		t.Fatal("closed stream ID reused")
	}

	if err := r.Register(9); err != ErrStreamExists {
		t.Fatal("old stream ID accepted")
	}

	if err := r.Register(11); err != nil {
		t.Fatal(err)
	}

	if err := r.Register(0); err != ErrInvalidStream {
		t.Fatal("zero ID accepted")
	}
}

func TestRegistryShutdown(t *testing.T) {
	r, err := NewStreamRegistry(128)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := r.Allocate(); err != nil {
		t.Fatal(err)
	}

	r.Close()

	if r.Count() != 0 || r.Available() != 0 {
		t.Fatal("registry not cleared")
	}

	if _, err := r.Allocate(); err != ErrRegistryClosed {
		t.Fatal("allocation after shutdown")
	}

	if err := r.Register(2); err != ErrRegistryClosed {
		t.Fatal("registration after shutdown")
	}
}

func TestRegistryInvalidLimits(t *testing.T) {
	for _, limit := range []int{-1, 0, 129, 1000000} {
		if _, err := NewStreamRegistry(limit); err == nil {
			t.Fatalf("invalid limit accepted: %d", limit)
		}
	}
}
