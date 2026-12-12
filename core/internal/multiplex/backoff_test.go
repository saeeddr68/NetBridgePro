package multiplex

import (
	"testing"
	"time"
)

func TestReconnectBackoffSequence(t *testing.T) {
	b, err := NewReconnectBackoff(
		time.Second,
		30*time.Second,
		false,
	)

	if err != nil {
		t.Fatal(err)
	}

	expected := []time.Duration{
		time.Second,
		2 * time.Second,
		4 * time.Second,
		8 * time.Second,
		16 * time.Second,
		30 * time.Second,
		30 * time.Second,
	}

	for i, want := range expected {
		got := b.Next()

		if got != want {
			t.Fatalf(
				"attempt %d: got %v want %v",
				i+1, got, want,
			)
		}

		t.Logf("Attempt %d: %v", i+1, got)
	}
}

func TestReconnectBackoffReset(t *testing.T) {
	b, err := NewReconnectBackoff(
		time.Second,
		30*time.Second,
		false,
	)

	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 100; i++ {
		b.Next()
	}

	b.Reset()

	if got := b.Next(); got != time.Second {
		t.Fatalf("reset returned %v", got)
	}

	t.Log("Initial delay restored")
}

func TestReconnectBackoffJitter(t *testing.T) {
	b, err := NewReconnectBackoff(
		time.Second,
		30*time.Second,
		true,
	)

	if err != nil {
		t.Fatal(err)
	}

	distinct := make(map[time.Duration]bool)

	for i := 0; i < 10000; i++ {
		b.Reset()

		delay := b.Next()

		if delay < 800*time.Millisecond ||
			delay > time.Second {
			t.Fatalf(
				"jitter outside allowed range: %v",
				delay,
			)
		}

		distinct[delay] = true
	}

	if len(distinct) < 2 {
		t.Fatal("jitter did not vary retry delays")
	}

	for i := 0; i < 100; i++ {
		b.Next()
	}

	for i := 0; i < 10000; i++ {
		delay := b.Next()

		if delay < 24*time.Second ||
			delay > 30*time.Second {
			t.Fatalf(
				"maximum jitter outside range: %v",
				delay,
			)
		}
	}

	t.Log("10000 initial jitter samples verified")
	t.Log("10000 maximum jitter samples verified")
	t.Log("Retry delay remains within limits")
}

func TestReconnectBackoffInvalidLimits(t *testing.T) {
	cases := []struct {
		initial time.Duration
		maximum time.Duration
	}{
		{0, time.Second},
		{-time.Second, time.Second},
		{2 * time.Second, time.Second},
		{time.Second, 0},
	}

	for _, item := range cases {
		if _, err := NewReconnectBackoff(
			item.initial,
			item.maximum,
			true,
		); err == nil {
			t.Fatal("invalid limits accepted")
		}
	}

	t.Log("Invalid configuration rejected")
}

func TestReconnectBackoffOverflowProtection(t *testing.T) {
	maximum := time.Duration(1<<63 - 1)

	b, err := NewReconnectBackoff(
		maximum/2+1,
		maximum,
		false,
	)

	if err != nil {
		t.Fatal(err)
	}

	b.Next()

	for i := 0; i < 100; i++ {
		if got := b.Next(); got != maximum {
			t.Fatalf("invalid capped delay: %v", got)
		}
	}

	t.Log("Duration overflow prevented")
}
