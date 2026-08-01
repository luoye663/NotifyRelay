package observability

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

func TestLoggerRedactsCredentialsAndTokenPatterns(t *testing.T) {
	var output bytes.Buffer
	logger := NewLogger(&output, "info")
	logger.Error("request failed", "password", "plain-password", "error", "upstream rejected nr_live_abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG", "url", "https://example.test/send?token=plain-token&ok=yes", slog.Group("request", "setup_token", "nested-secret"))
	logged := output.String()
	for _, secret := range []string{"plain-password", "plain-token", "nested-secret", "nr_live_abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG"} {
		if strings.Contains(logged, secret) {
			t.Fatalf("log contains credential %q: %s", secret, logged)
		}
	}
	if !strings.Contains(logged, redacted) {
		t.Fatalf("log does not contain redaction marker: %s", logged)
	}
}

func TestLoggerRedactsNestedSecretsHeadersAndURLPaths(t *testing.T) {
	const canary = "stage13-secret-canary-4d91"
	var output bytes.Buffer
	logger := NewLogger(&output, "info")
	logger.Error("provider failed",
		"request", map[string]any{
			"Authorization": "Bearer " + canary,
			"Set-Cookie":    "session=" + canary,
			"smtpPassword":  canary,
			"nested":        []any{map[string]string{"Webhook_Token": canary}},
		},
		"error", errors.New("POST https://api.telegram.org/bot"+canary+"/sendMessage?Access_Token="+canary+" failed"),
	)
	logged := output.String()
	if strings.Contains(logged, canary) || strings.Contains(logged, "/bot") || strings.Contains(logged, "Access_Token") {
		t.Fatalf("structured log leaked secret URL material: %s", logged)
	}
	if !strings.Contains(logged, "api.telegram.org/sendMessage") || !strings.Contains(logged, redacted) {
		t.Fatalf("safe host/operation or redaction marker missing: %s", logged)
	}
}

func TestLoggerRedactsDynamicRecordMessage(t *testing.T) {
	const canary = "dynamic-message-canary"
	var output bytes.Buffer
	logger := NewLogger(&output, "info")
	logger.Error("request nr_live_" + canary + " failed at https://hooks.example/private-" + canary + "?access_token=" + canary)
	logged := output.String()
	if strings.Contains(logged, canary) || strings.Contains(logged, "private-") || strings.Contains(logged, "access_token") {
		t.Fatalf("record message leaked dynamic secret material: %s", logged)
	}
	if !strings.Contains(logged, redacted) || !strings.Contains(logged, "hooks.example") {
		t.Fatalf("record message omitted safe redacted context: %s", logged)
	}
}
