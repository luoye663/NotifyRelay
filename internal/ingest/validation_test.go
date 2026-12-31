package ingest

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestNormalizeStrictLimitsAndStableHash(t *testing.T) {
	now := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	first, err := Normalize(MessageInput{Title: strings.Repeat("界", 256), Content: "body", Tags: []string{"a", "a"}, Metadata: map[string]any{"a": map[string]any{"b": "c"}}}, now)
	if err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	second, err := Normalize(MessageInput{Title: strings.Repeat("界", 256), Content: "body", Tags: []string{"a"}, Metadata: map[string]any{"a": map[string]any{"b": "c"}}}, now.Add(time.Hour))
	if err != nil || first.IdempotencyHash != second.IdempotencyHash {
		t.Fatalf("omitted scheduled_at hash changed: %v", err)
	}
	withRoutes, err := NormalizeRequest(MessageInput{Title: strings.Repeat("界", 256), Content: "body", Tags: []string{"a"}, Metadata: map[string]any{"a": map[string]any{"b": "c"}}}, Options{AlsoApplyRoutes: true}, now)
	if err != nil || withRoutes.IdempotencyHash == first.IdempotencyHash {
		t.Fatalf("also_apply_routes did not change hash: err=%v", err)
	}
	alsoTrue := true
	withBodyRoutes, err := NormalizeRequest(MessageInput{Title: strings.Repeat("界", 256), Content: "body", Tags: []string{"a"}, Metadata: map[string]any{"a": map[string]any{"b": "c"}}, AlsoApplyRoutes: &alsoTrue}, Options{}, now)
	if err != nil || withBodyRoutes.IdempotencyHash != withRoutes.IdempotencyHash || !withBodyRoutes.AlsoApplyRoutes {
		t.Fatalf("body also_apply_routes mismatch: err=%v hash=%q want=%q", err, withBodyRoutes.IdempotencyHash, withRoutes.IdempotencyHash)
	}
	if _, err = Normalize(MessageInput{Title: "no content", Content: ""}, now); !errors.Is(err, ErrValidation) {
		t.Fatalf("empty content error = %v", err)
	}
	if _, err = Normalize(MessageInput{Title: strings.Repeat("界", 257), Content: "body"}, now); !errors.Is(err, ErrValidation) {
		t.Fatalf("title error = %v", err)
	}
	if _, err = Normalize(MessageInput{Content: strings.Repeat("x", 64<<10+1)}, now); !errors.Is(err, ErrValidation) {
		t.Fatalf("content error = %v", err)
	}
	if _, err = Normalize(MessageInput{Content: "ok", IdempotencyKey: "a\x00b"}, now); !errors.Is(err, ErrValidation) {
		t.Fatalf("invalid idempotency key error = %v", err)
	}
	deep := any("x")
	for range 9 {
		deep = []any{deep}
	}
	if _, err = Normalize(MessageInput{Content: "x", Metadata: map[string]any{"deep": deep}}, now); !errors.Is(err, ErrValidation) {
		t.Fatalf("depth error = %v", err)
	}
	late := now.Add(31 * 24 * time.Hour)
	if _, err = Normalize(MessageInput{Content: "x", ScheduledAt: &late}, now); !errors.Is(err, ErrValidation) {
		t.Fatalf("schedule error = %v", err)
	}
}

func TestGroupKeyScopeAndIdempotency(t *testing.T) {
	a, err := Normalize(MessageInput{Content: "ok", GroupKey: "  cpu  "}, time.Now())
	if err != nil || a.GroupKey != "cpu" {
		t.Fatal(a, err)
	}
	b, _ := Normalize(MessageInput{Content: "ok", GroupKey: "disk"}, time.Now())
	if a.IdempotencyHash == b.IdempotencyHash {
		t.Fatal("group key not included")
	}
	for _, key := range []string{"cpu\x00host", "queue\ndepth", strings.Repeat("界", 129)} {
		if _, err := Normalize(MessageInput{Content: "ok", GroupKey: key}, time.Now()); !errors.Is(err, ErrValidation) {
			t.Fatal(key, err)
		}
	}
}
