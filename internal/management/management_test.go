package management

import (
	"context"
	"encoding/base64"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/clock"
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

type advancingClock struct{ now time.Time }

func (c *advancingClock) Now() time.Time { return c.now }

func TestDashboardCacheFreshness(t *testing.T) {
	store := &countingDashboardStore{clockStore: clockStore{}}
	c := &advancingClock{now: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)}
	service := New(store, c)
	var clients sync.WaitGroup
	start := make(chan struct{})
	for range 12 {
		clients.Go(func() {
			<-start
			if _, err := service.Dashboard(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	clients.Wait()
	if store.calls != 1 {
		t.Fatalf("calls=%d want 1", store.calls)
	}
	c.now = c.now.Add(59 * time.Second)
	value, err := service.Dashboard(t.Context())
	if err != nil || value.SampledAtMS != store.dashboardAt.UnixMilli() || value.RefreshAfterMS != 1000 || store.calls != 1 {
		t.Fatalf("cache hit=%+v calls=%d err=%v", value, store.calls, err)
	}
	c.now = c.now.Add(time.Second)
	if _, err := service.Dashboard(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.calls != 2 {
		t.Fatalf("calls=%d want 2", store.calls)
	}
}

type countingDashboardStore struct {
	clockStore
	calls int
}

func (s *countingDashboardStore) Dashboard(_ context.Context, at time.Time) (Dashboard, error) {
	s.calls++
	s.dashboardAt = at
	return Dashboard{Pending: int64(s.calls)}, nil
}
func (s *clockStore) Message(context.Context, string) (Message, error) { return Message{}, nil }
func (s *clockStore) CancelMessage(_ context.Context, _ string, _ Actor, at time.Time) error {
	s.cancelAt = at
	return nil
}
func (s *clockStore) AuditLogs(context.Context, ListOptions) (Page[AuditLog], error) {
	return Page[AuditLog]{}, nil
}
func (s *clockStore) Trends(_ context.Context, at time.Time, history time.Duration) (Trends, error) {
	return Trends{FromMS: at.Add(-history).UnixMilli(), ToMS: at.UnixMilli()}, nil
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
	key := strings.Repeat("界", 256)
	if _, err := service.Messages(t.Context(), "", 50, ListOptions{RouteKey: key, Source: key}); err != nil {
		t.Fatalf("256 character filters: %v", err)
	}
	invalidMessages := []ListOptions{{Status: "unknown"}, {Level: "fatal"}, {FromMS: 2, ToMS: 1}, {Source: string(make([]byte, 257))}, {RouteKey: key + "界"}}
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

func TestRuntimeMetricSettingsValidation(t *testing.T) {
	store := &clockStore{}
	service := New(store, clock.Fixed{Time: time.Now()})
	base := Settings{CompletedDays: 7, DeadDays: 30, AuditDays: 90, RuntimeSampleIntervalSeconds: 15, RuntimeHistoryRetentionHours: 168, MaxPendingDeliveries: 1000, MaxOpenDigestBuckets: 100, MaxDatabaseBytes: 5 << 30, MinFreeDiskBytes: 2 << 30, MinFreeDiskPercent: 10, Timezone: "UTC"}
	if _, err := service.UpdateSettings(context.Background(), base, Actor{}); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*Settings){
		func(value *Settings) { value.RuntimeSampleIntervalSeconds = 4 },
		func(value *Settings) { value.RuntimeSampleIntervalSeconds = 301 },
		func(value *Settings) { value.RuntimeHistoryRetentionHours = 721 },
		func(value *Settings) { value.RuntimeSampleIntervalSeconds, value.RuntimeHistoryRetentionHours = 5, 720 },
	} {
		value := base
		mutate(&value)
		if _, err := service.UpdateSettings(context.Background(), value, Actor{}); err != ErrInvalid {
			t.Fatalf("settings %+v error = %v", value, err)
		}
	}
}

type settingsCacheStore struct {
	clockStore
	mu      sync.Mutex
	value   Settings
	reads   int
	updates int
}

func (s *settingsCacheStore) Settings(context.Context) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	return s.value, nil
}

func (s *settingsCacheStore) UpdateSettings(_ context.Context, value Settings, _ Actor, at time.Time) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settingsAt = at
	s.updates++
	s.value = value
	return value, nil
}

func TestSettingsCacheSerializesLoadAndReflectsUpdateImmediately(t *testing.T) {
	store := &settingsCacheStore{value: Settings{MaxPendingDeliveries: 200000, Timezone: "UTC"}}
	service := New(store, clock.Fixed{Time: time.Date(2026, 8, 2, 0, 0, 0, 0, time.UTC)})
	start := make(chan struct{})
	results := make(chan Settings, 32)
	var workers sync.WaitGroup
	for range 32 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			value, err := service.Settings(context.Background())
			if err != nil {
				t.Errorf("Settings: %v", err)
				return
			}
			results <- value
		}()
	}
	close(start)
	workers.Wait()
	close(results)
	for value := range results {
		if value.MaxPendingDeliveries != 200000 {
			t.Fatalf("cached value=%d", value.MaxPendingDeliveries)
		}
	}
	store.mu.Lock()
	reads := store.reads
	store.mu.Unlock()
	if reads != 1 {
		t.Fatalf("store settings reads=%d want 1", reads)
	}

	updated, err := service.UpdateSettings(context.Background(), Settings{CompletedDays: 7, DeadDays: 30, AuditDays: 90, MaxPendingDeliveries: 300000, MaxOpenDigestBuckets: 10000, MaxDatabaseBytes: 5 << 30, MinFreeDiskBytes: 2 << 30, MinFreeDiskPercent: 10, Timezone: "UTC"}, Actor{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := service.Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.MaxPendingDeliveries != updated.MaxPendingDeliveries || got.MaxPendingDeliveries != 300000 {
		t.Fatalf("settings after update=%d want 300000", got.MaxPendingDeliveries)
	}
	store.mu.Lock()
	reads, updates := store.reads, store.updates
	store.mu.Unlock()
	if reads != 1 || updates != 1 {
		t.Fatalf("store reads=%d updates=%d", reads, updates)
	}
}

func TestUpdateSettingsNotifiesRuntimeConsumers(t *testing.T) {
	store := &clockStore{}
	service := New(store, clock.Fixed{Time: time.Date(2026, 8, 2, 0, 0, 0, 0, time.UTC)})
	var received Settings
	service.SetOnSettingsChanged(func(_ context.Context, value Settings) error {
		received = value
		return nil
	})
	input := Settings{CompletedDays: 7, DeadDays: 30, AuditDays: 90, RuntimeSampleIntervalSeconds: 15, RuntimeHistoryRetentionHours: 168, MaxPendingDeliveries: 200000, MaxOpenDigestBuckets: 10000, MaxDatabaseBytes: 5 << 30, MinFreeDiskBytes: 2 << 30, MinFreeDiskPercent: 10, Timezone: "Asia/Shanghai", UseOutboundProxy: true, OutboundProxyURL: "http://proxy.example:8080"}
	if _, err := service.UpdateSettings(context.Background(), input, Actor{}); err != nil {
		t.Fatal(err)
	}
	if received.Timezone != "Asia/Shanghai" || !received.UseOutboundProxy || received.OutboundProxyURL != "http://proxy.example:8080" {
		t.Fatalf("runtime update=%+v", received)
	}
}
