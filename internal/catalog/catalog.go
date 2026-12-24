// Package catalog tracks the availability of individual metadata segments across shards.
package catalog

import "time"

// Status describes the outcome of loading a catalog segment.
type Status int

const (
	StatusPending Status = iota
	StatusLoaded
	StatusPartial
	StatusForbidden // SQLSTATE 42501
	StatusTimeout
	StatusFailed
)

func (s Status) String() string {
	switch s {
	case StatusLoaded:
		return "loaded"
	case StatusPartial:
		return "partial"
	case StatusForbidden:
		return "forbidden"
	case StatusTimeout:
		return "timeout"
	case StatusFailed:
		return "failed"
	default:
		return "pending"
	}
}

// LoadState records the last load attempt for one segment.
type LoadState struct {
	Status   Status
	Error    string
	LoadedAt time.Time // Last attempt, not last success.
	ShardsOK int
	ShardsN  int
}

// Coverage summarizes how many shards supplied metadata.
func (l LoadState) Coverage() string {
	if l.ShardsN <= 0 {
		return ""
	}
	return itoa(l.ShardsOK) + "/" + itoa(l.ShardsN)
}

// Degraded reports partial or failed loads.
// A segment that has not been requested is not degraded.
func (l LoadState) Degraded() bool {
	return l.Status != StatusLoaded && l.Status != StatusPending
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
