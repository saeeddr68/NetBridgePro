package multiplex

import "time"

const (
	BalancerRTTStep           = 25 * time.Millisecond
	BalancerMaxRTTPenalty     = 16
	BalancerUnknownRTTPenalty = 8
	BalancerMissPenalty       = 32
)

type balanceCandidate struct {
	ID        uint64
	Available int
	Reserved  int
	Heartbeat HeartbeatStatus
}

func (c balanceCandidate) capacity() int {
	if c.Available <= 0 ||
		c.Reserved < 0 ||
		c.Reserved >= c.Available {
		return 0
	}

	return c.Available - c.Reserved
}

func (c balanceCandidate) score() (int, bool) {
	capacity := c.capacity()

	if c.ID == 0 ||
		capacity == 0 ||
		!c.Heartbeat.Healthy ||
		c.Heartbeat.Misses < 0 ||
		c.Heartbeat.Misses >= HeartbeatMaxMisses {
		return 0, false
	}

	penalty := BalancerUnknownRTTPenalty

	if c.Heartbeat.Received > 0 &&
		c.Heartbeat.RTT >= 0 {

		steps := c.Heartbeat.RTT / BalancerRTTStep

		if steps > BalancerMaxRTTPenalty {
			steps = BalancerMaxRTTPenalty
		}

		penalty = int(steps)
	}

	score := capacity -
		penalty -
		c.Heartbeat.Misses*BalancerMissPenalty

	return score, true
}

func chooseBalanceCandidate(
	candidates []balanceCandidate,
) (balanceCandidate, bool) {
	var selected balanceCandidate
	var bestScore int
	found := false

	for _, candidate := range candidates {
		score, eligible := candidate.score()

		if !eligible {
			continue
		}

		if !found ||
			score > bestScore ||
			(score == bestScore &&
				candidate.capacity() > selected.capacity()) ||
			(score == bestScore &&
				candidate.capacity() == selected.capacity() &&
				candidate.ID < selected.ID) {

			selected = candidate
			bestScore = score
			found = true
		}
	}

	return selected, found
}
