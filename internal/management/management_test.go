package management

import (
	"context"
	"encoding/base64"
	"testing"
	"time"

	"github.com/yourname/notifyrelay/internal/clock"
)

func TestCursorRoundTripAndRejectsMalformedValues(t *testing.T) {
	want := Cursor{TimeMS: 1234, ID: "message-01"}
	got, err := DecodeCursor(EncodeCursor(want))
	if err != nil || got == nil || *got != want {
		t.Fatalf("round trip = %#v, %v", got, err)
	}
	trailingJSON := base64.RawURLEncoding.EncodeToString([]byte(`{"t":1234,"i":"message-01"}{}`))
	trailingText := base64.RawURLEncoding.EncodeToString([]byte(`{"t":1234,"i":"message-01"}x`))
	for _, value := range []string{"not-base64!", EncodeCursor(Cursor{}), "e30", trailingJSON, trailingText, EncodeCursor(Cursor{TimeMS: 1, ID: " message"}), EncodeCursor(Cursor{TimeMS: 1, ID: "message\n"})} {
		if _, err := DecodeCursor(value); err != ErrInvalid {
			t.Fatalf("DecodeCursor(%q) error = %v", value, err)
		}
	}
	withWhitespace := base64.RawURLEncoding.EncodeToString([]byte("  {\"t\":1234,\"i\":\"message-01\"} \n"))
	if got, err := DecodeCursor(withWhitespace); err != nil || got == nil || *got != want {
		t.Fatalf("cursor with JSON whitespace = %#v, %v", got, err)
	}
}

type clockStore struct{ cancelAt, dashboardAt, settingsAt time.Time }

func (s *clockStore) Messages(context.Context, ListOptions) (Page[Message], error) {
	return Page[Message]{}, nil
}
func (s *clockStore) Message(context.Context, string) (Message, error) { return Message{}, nil }
func (s *clockStore) CancelMessage(_ context.Context, _ string, _ Actor, at time.Time) error {
	s.cancelAt = at
	return nil
}
func (s *clockStore) AuditLogs(context.Context, ListOptions) (Page[AuditLog], error) {
	return Page[AuditLog]{}, nil
}
func (s *clockStore) Dashboard(_ context.Context, at time.Time) (Dashboard, error) {
	s.dashboardAt = at
	return Dashboard{}, nil
}
func (s *clockStore) Settings(context.Context) (Settings, error) { return Settings{}, nil }
func (s *clockStore) UpdateSettings(_ context.Context, value Settings, _ Actor, at time.Time) (Settings, error) {
	s.settingsAt = at
	return value, nil
}

func TestServiceUsesInjectedClockAndValidatesFilters(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	store := &clockStore{}
	service := New(store, clock.Fixed{Time: now})
	if err := service.CancelMessage(context.Background(), "message", Actor{}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Dashboard(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := service.UpdateSettings(context.Background(), Settings{RetentionDays: 30, BacklogWarningThreshold: 1000, Timezone: "UTC"}, Actor{}); err != nil {
		t.Fatal(err)
	}
	if store.cancelAt != now || store.dashboardAt != now || store.settingsAt != now {
		t.Fatalf("injected times = %v %v %v", store.cancelAt, store.dashboardAt, store.settingsAt)
	}
	invalidMessages := []ListOptions{{Status: "unknown"}, {Level: "fatal"}, {FromMS: 2, ToMS: 1}, {Source: string(make([]byte, 257))}}
	for _, filters := range invalidMessages {
		if _, err := service.Messages(context.Background(), "", 50, filters); err != ErrInvalid {
			t.Fatalf("Messages(%+v) error = %v", filters, err)
		}
	}
	invalidAudits := []ListOptions{{Actor: "root"}, {Action: "bad action"}, {Resource: string(make([]byte, 65))}, {FromMS: 2, ToMS: 1}}
	for _, filters := range invalidAudits {
		if _, err := service.AuditLogs(context.Background(), "", 50, filters); err != ErrInvalid {
			t.Fatalf("AuditLogs(%+v) error = %v", filters, err)
		}
	}
}
