// Package retrypolicy defines durable delivery retry and circuit-breaker policy.
package retrypolicy

import (
	"errors"
	"sort"
)

var ErrInvalid = errors.New("invalid retry policy")

type StatusRange struct {
	From int `json:"from"`
	To   int `json:"to"`
}

type Policy struct {
	BackoffSeconds          []int         `json:"backoff_seconds"`
	JitterPercent           int           `json:"jitter_percent"`
	RetryNetworkErrors      bool          `json:"retry_network_errors"`
	RetryTimeouts           bool          `json:"retry_timeouts"`
	RetryResponseReadErrors bool          `json:"retry_response_read_errors"`
	RetryHTTPStatusRanges   []StatusRange `json:"retry_http_status_ranges"`
	RespectRetryAfter       bool          `json:"respect_retry_after"`
	MaxRetryAfterSeconds    int           `json:"max_retry_after_seconds"`
	CircuitBreakerEnabled   bool          `json:"circuit_breaker_enabled"`
	CircuitFailureThreshold int           `json:"circuit_failure_threshold"`
	CircuitBlockSeconds     []int         `json:"circuit_block_seconds"`
}

func Default() Policy {
	return Policy{
		BackoffSeconds:          []int{1, 5, 30, 120, 600, 1800, 3600, 3600},
		JitterPercent:           30,
		RetryNetworkErrors:      true,
		RetryTimeouts:           true,
		RetryResponseReadErrors: true,
		RetryHTTPStatusRanges: []StatusRange{
			{From: 408, To: 408},
			{From: 425, To: 425},
			{From: 429, To: 429},
			{From: 500, To: 599},
		},
		RespectRetryAfter:       true,
		MaxRetryAfterSeconds:    86400,
		CircuitBreakerEnabled:   true,
		CircuitFailureThreshold: 5,
		CircuitBlockSeconds:     []int{30, 60, 120, 300, 900},
	}
}

func (p Policy) IsZero() bool {
	return len(p.BackoffSeconds) == 0 && p.JitterPercent == 0 &&
		!p.RetryNetworkErrors && !p.RetryTimeouts && !p.RetryResponseReadErrors &&
		len(p.RetryHTTPStatusRanges) == 0 && !p.RespectRetryAfter &&
		p.MaxRetryAfterSeconds == 0 && !p.CircuitBreakerEnabled &&
		p.CircuitFailureThreshold == 0 && len(p.CircuitBlockSeconds) == 0
}

func (p Policy) Validate() error {
	if len(p.BackoffSeconds) < 1 || len(p.BackoffSeconds) > 32 ||
		p.JitterPercent < 0 || p.JitterPercent > 50 ||
		len(p.RetryHTTPStatusRanges) > 32 ||
		p.MaxRetryAfterSeconds < 1 || p.MaxRetryAfterSeconds > 86400 ||
		p.CircuitFailureThreshold < 1 || p.CircuitFailureThreshold > 100 ||
		len(p.CircuitBlockSeconds) < 1 || len(p.CircuitBlockSeconds) > 16 {
		return ErrInvalid
	}
	if !validDurations(p.BackoffSeconds) || !validDurations(p.CircuitBlockSeconds) {
		return ErrInvalid
	}
	previous := 99
	for _, item := range p.RetryHTTPStatusRanges {
		if item.From < 100 || item.To > 599 || item.From > item.To || item.From <= previous {
			return ErrInvalid
		}
		for _, protected := range []int{400, 401, 403, 404, 422} {
			if item.From <= protected && protected <= item.To {
				return ErrInvalid
			}
		}
		previous = item.To
	}
	return nil
}

func validDurations(values []int) bool {
	previous := 0
	for _, value := range values {
		if value < 1 || value > 86400 || value < previous {
			return false
		}
		previous = value
	}
	return true
}

func (p Policy) RetriesHTTPStatus(status int) bool {
	index := sort.Search(len(p.RetryHTTPStatusRanges), func(i int) bool {
		return p.RetryHTTPStatusRanges[i].To >= status
	})
	return index < len(p.RetryHTTPStatusRanges) && p.RetryHTTPStatusRanges[index].From <= status
}
