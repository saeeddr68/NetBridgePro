package multiplex

import (
	"errors"
	"math/rand/v2"
	"time"
)

const (
	ReconnectInitialDelay = time.Second
	ReconnectMaximumDelay = 30 * time.Second
	ReconnectDialTimeout  = 10 * time.Second
)

// ReconnectBackoff is owned by one reconnect worker.
// It must not be shared concurrently.
type ReconnectBackoff struct {
	initial time.Duration
	maximum time.Duration
	current time.Duration
	jitter  bool
}

func NewReconnectBackoff(
	initial time.Duration,
	maximum time.Duration,
	jitter bool,
) (*ReconnectBackoff, error) {
	if initial <= 0 || maximum < initial {
		return nil, errors.New(
			"invalid reconnect backoff limits",
		)
	}

	return &ReconnectBackoff{
		initial: initial,
		maximum: maximum,
		current: initial,
		jitter:  jitter,
	}, nil
}

// Next returns the next retry delay and advances
// the exponential sequence without overflowing.
func (b *ReconnectBackoff) Next() time.Duration {
	base := b.current

	if b.current >= b.maximum-b.current {
		b.current = b.maximum
	} else {
		b.current *= 2
	}

	if !b.jitter {
		return base
	}

	spread := base / 5

	if spread == 0 {
		return base
	}

	reduction := time.Duration(
		rand.Int64N(int64(spread) + 1),
	)

	return base - reduction
}

// Reset restores the initial retry delay.
func (b *ReconnectBackoff) Reset() {
	b.current = b.initial
}
