package queue

import (
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/retrypolicy"
)

func TestRetryPolicyControlsBackoffAndFailureClasses(t *testing.T) {
	policy := retrypolicy.Default()
	policy.BackoffSeconds = []int{2, 10}
	manager := &Manager{customJitter: true, jitter: func(value time.Duration) time.Duration { return value }}
	if got := manager.backoff(1, policy); got != 2*time.Second {
		t.Fatalf("first backoff=%v", got)
	}
	if got := manager.backoff(10, policy); got != 10*time.Second {
		t.Fatalf("repeated backoff=%v", got)
	}
	runtime := &runtime{channel: Channel{ProviderType: "generic_webhook"}}
	policy.RetryNetworkErrors = false
	if runtime.retryable(providers.SendResult{Retryable: true, ProviderCode: "NETWORK_ERROR"}, policy) {
		t.Fatal("network error retried while disabled")
	}
	policy.RetryHTTPStatusRanges = []retrypolicy.StatusRange{{From: 503, To: 503}}
	if !runtime.retryable(providers.SendResult{HTTPStatus: 503}, policy) {
		t.Fatal("configured HTTP status was not retried")
	}
	if runtime.retryable(providers.SendResult{Retryable: true, HTTPStatus: 500}, policy) {
		t.Fatal("unconfigured HTTP status was retried")
	}
	runtime.channel.ProviderType = "smtp"
	if !runtime.retryable(providers.SendResult{Retryable: true, HTTPStatus: 450}, policy) {
		t.Fatal("SMTP provider classification was overridden by HTTP policy")
	}
}

func TestCircuitBlockUsesPolicySequence(t *testing.T) {
	policy := retrypolicy.Default()
	policy.CircuitBlockSeconds = []int{3, 9}
	if delay, level := nextCircuitBlock(policy, 0); delay != 3*time.Second || level != 1 {
		t.Fatalf("first block=%v level=%d", delay, level)
	}
	if delay, level := nextCircuitBlock(policy, 8); delay != 9*time.Second || level != 9 {
		t.Fatalf("last block=%v level=%d", delay, level)
	}
}
