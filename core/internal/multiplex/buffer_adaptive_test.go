package multiplex

import (
	"bytes"
	"context"
	"math/rand"
	"testing"
)

func TestBufferAdaptiveGrowth(t *testing.T) {
	b, err := NewStreamBuffer(InitialStreamWindow)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	unit := MaxDataFrameSize
	first := bytes.Repeat([]byte{0x41}, unit)

	if _, err := b.Write(first); err != nil {
		t.Fatal(err)
	}

	if len(b.data) != unit {
		t.Fatalf("initial allocation: %d", len(b.data))
	}

	prefix := make([]byte, unit/2)

	if n, err := b.Read(context.Background(), prefix); err != nil ||
		n != len(prefix) || !bytes.Equal(prefix, first[:len(prefix)]) {
		t.Fatal("incorrect first read")
	}

	second := bytes.Repeat([]byte{0x42}, unit/2)
	third := bytes.Repeat([]byte{0x43}, unit)

	if _, err := b.Write(second); err != nil {
		t.Fatal(err)
	}

	if _, err := b.Write(third); err != nil {
		t.Fatal(err)
	}

	if len(b.data) != 2*unit {
		t.Fatalf("incorrect grown allocation: %d", len(b.data))
	}

	want := append([]byte{}, first[len(prefix):]...)
	want = append(want, second...)
	want = append(want, third...)

	got := make([]byte, len(want))
	n, err := b.Read(context.Background(), got)

	if err != nil || n != len(want) || !bytes.Equal(got, want) {
		t.Fatal("wrapped data corrupted during growth")
	}

	t.Log("Wrapped ring growth: VERIFIED")
}

func TestBufferAdaptiveCapacity(t *testing.T) {
	b, err := NewStreamBuffer(InitialStreamWindow)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	want := make([]byte, InitialStreamWindow)

	for i := range want {
		want[i] = byte(i % 251)
	}

	for offset := 0; offset < len(want); {
		end := min(offset+MaxDataFrameSize, len(want))

		if _, err := b.Write(want[offset:end]); err != nil {
			t.Fatal(err)
		}

		if len(b.data) > InitialStreamWindow {
			t.Fatal("physical capacity exceeded")
		}

		offset = end
	}

	if b.Len() != InitialStreamWindow {
		t.Fatal("logical capacity changed")
	}

	if _, err := b.Write([]byte{1}); err != ErrBufferFull {
		t.Fatal("overflow accepted")
	}

	b.Finish()

	got := make([]byte, len(want))
	n, err := b.Read(context.Background(), got)

	if err != nil || n != len(want) || !bytes.Equal(got, want) {
		t.Fatal("full buffer read failed")
	}

	if b.data != nil {
		t.Fatal("finished buffer retained storage")
	}

	t.Log("Logical capacity and cleanup: VERIFIED")
}

func TestBufferAdaptiveRandomized(t *testing.T) {
	for _, capacity := range []int{1, 7, 16385, 65539, InitialStreamWindow} {
		b, err := NewStreamBuffer(capacity)
		if err != nil {
			t.Fatal(err)
		}

		rng := rand.New(rand.NewSource(int64(capacity)))
		model := make([]byte, 0, capacity)

		for i := 0; i < 3000; i++ {
			if len(model) == 0 || rng.Intn(2) == 0 {
				p := make([]byte, 1+rng.Intn(min(capacity, 8192)))
				rng.Read(p)

				n, err := b.Write(p)

				if len(p) > capacity-len(model) {
					if n != 0 || err != ErrBufferFull {
						t.Fatal("overflow contract violated")
					}
				} else {
					if err != nil || n != len(p) {
						t.Fatal("valid write rejected")
					}
					model = append(model, p...)
				}
			} else {
				p := make([]byte, 1+rng.Intn(min(capacity, 8192)))
				want := min(len(p), len(model))
				n, err := b.Read(context.Background(), p)

				if err != nil || n != want ||
					!bytes.Equal(p[:n], model[:want]) {
					t.Fatalf("FIFO mismatch: capacity=%d step=%d", capacity, i)
				}

				model = model[want:]
			}

			if b.Len() != len(model) ||
				len(b.data) > capacity ||
				len(b.data) < len(model) {
				t.Fatal("buffer invariant violated")
			}
		}

		b.Close()

		if b.data != nil || b.Len() != 0 {
			t.Fatal("storage not released")
		}
	}

	t.Log("15000 deterministic randomized operations verified")
}

func TestBufferAdaptiveSmallWrites(t *testing.T) {
	b, err := NewStreamBuffer(InitialStreamWindow)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	p := []byte{0x42}
	got := make([]byte, 1)

	for i := 0; i < 1000; i++ {
		if _, err := b.Write(p); err != nil {
			t.Fatal(err)
		}

		n, err := b.Read(context.Background(), got)

		if err != nil || n != 1 || got[0] != p[0] {
			t.Fatal("small transfer corrupted")
		}

		if len(b.data) != MaxDataFrameSize {
			t.Fatal("unnecessary buffer growth")
		}
	}

	t.Log("1000 small transfers without unnecessary growth")
}
