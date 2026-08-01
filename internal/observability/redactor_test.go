package observability

import (
	"bytes"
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
