package templates

import (
	"strings"
	"testing"
	"time"
)

func TestFunctionWhitelistMetadataAndEscaping(t *testing.T) {
	engine := NewEngine(time.UTC)
	message := SampleMessage()
	message.Title = `<b>_alert_</b>`
	draft := Draft{Format: "text", BodyTemplate: `{{ upper (trim " ok ") }}|{{ metadata "server.name" }}|{{ hasTag "env:prod" }}|{{ escapeMarkdownV2 .Title }}|{{ escapeJSON .Title }}`}
	output, err := engine.Render("test", 1, draft, message)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.Body, `OK|api-01|true|<b\>\_alert\_</b\>|<b>_alert_</b>`) {
		t.Fatalf("unexpected output %q", output.Body)
	}
	_, err = engine.Compile("bad", 1, Draft{Format: "text", BodyTemplate: `{{ env "HOME" }}`})
	if err == nil || !strings.Contains(err.Error(), "function") {
		t.Fatalf("non-whitelisted function error = %v", err)
	}
}

func TestEscapeMarkdownV2EscapesBackslash(t *testing.T) {
	if got := escapeMarkdownV2(`path\name_alert`); got != `path\\name\_alert` {
		t.Fatalf("escaped MarkdownV2=%q", got)
	}
}

func TestHTMLJSONAndCacheVersion(t *testing.T) {
	engine := NewEngine(time.UTC)
	message := SampleMessage()
	message.Content = `<script>alert("x")</script>`
	html, err := engine.Render("mail", 1, Draft{Format: "html", BodyTemplate: `{{ .Content }}`}, message)
	if err != nil || strings.Contains(html.Body, "<script>") {
		t.Fatalf("HTML escaping output=%q err=%v", html.Body, err)
	}
	jsonOutput, err := engine.Render("json", 1, Draft{Format: "json", BodyTemplate: `{"content":{{ json .Content }}}`}, message)
	if err != nil || !strings.Contains(jsonOutput.Body, `\u003cscript\u003e`) {
		t.Fatalf("JSON output=%q err=%v", jsonOutput.Body, err)
	}
	first, _ := engine.Render("versioned", 1, Draft{Format: "text", BodyTemplate: "old"}, message)
	second, _ := engine.Render("versioned", 2, Draft{Format: "text", BodyTemplate: "new"}, message)
	if first.Body != "old" || second.Body != "new" {
		t.Fatalf("cache reused stale template: %q %q", first.Body, second.Body)
	}
}

func TestInvalidJSONOversizeAndSafeLocation(t *testing.T) {
	engine := NewEngine(time.UTC)
	_, err := engine.Render("card", 1, Draft{Format: "card", BodyTemplate: `{"broken":`}, SampleMessage())
	if err == nil || !strings.Contains(err.Error(), "line 1 column 1") {
		t.Fatalf("invalid JSON error = %v", err)
	}
	_, err = engine.Render("large", 1, Draft{Format: "text", BodyTemplate: strings.Repeat("x", HardOutputBytes+1)}, SampleMessage())
	if err == nil || !strings.Contains(err.Error(), "hard limit") {
		t.Fatalf("oversize error = %v", err)
	}
	_, err = engine.Compile("/server/private/path", 1, Draft{Format: "text", BodyTemplate: "{{\n.bad"})
	if err == nil || strings.Contains(err.Error(), "/server/private/path") {
		t.Fatalf("unsafe parse error = %v", err)
	}
}

func TestMetadataDepthLimit(t *testing.T) {
	message := SampleMessage()
	message.Metadata = map[string]any{"a": map[string]any{"b": map[string]any{"c": map[string]any{"d": map[string]any{"e": map[string]any{"f": map[string]any{"g": map[string]any{"h": map[string]any{"i": "hidden"}}}}}}}}}
	output, err := NewEngine(time.UTC).Render("depth", 1, Draft{Format: "text", BodyTemplate: `{{ default "missing" (metadata "a.b.c.d.e.f.g.h.i") }}`}, message)
	if err != nil || output.Body != "missing" {
		t.Fatalf("depth output=%q err=%v", output.Body, err)
	}
}

func TestDigestContext(t *testing.T) {
	output, err := NewEngine(time.UTC).RenderDigest("digest", 1, Draft{Format: "digest", BodyTemplate: `{{ .Key }}|{{ .TotalCount }}|{{ (index .Items 0).Title }}`}, DigestContext{Key: "ops", TotalCount: 3, Items: []TemplateMessage{{Title: "Alert"}}})
	if err != nil || output.Body != "ops|3|Alert" {
		t.Fatalf("digest output=%q err=%v", output.Body, err)
	}
}

func TestLocalTimeUsesConfiguredLocation(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	message := SampleMessage()
	message.CreatedAt = time.Date(2026, 8, 1, 0, 30, 0, 0, time.UTC)
	output, err := NewEngine(shanghai).Render("timezone", 1, Draft{Format: "text", BodyTemplate: `{{ date "2006-01-02 15:04 -07:00" (localTime .CreatedAt) }}`}, message)
	if err != nil || output.Body != "2026-08-01 08:30 +08:00" {
		t.Fatalf("local time output=%q err=%v", output.Body, err)
	}
}

func TestDefaultDigestIncludesAllCounts(t *testing.T) {
	var draft Draft
	for _, item := range DefaultTemplates(time.Unix(0, 0)) {
		if item.ID == "builtin.digest.summary" {
			draft = item.Draft
			break
		}
	}
	output, err := NewEngine(time.UTC).RenderDigest("builtin.digest.summary", 1, draft, DigestContext{Key: "ops", TotalCount: 9, StoredCount: 4, DroppedCount: 5})
	if err != nil || !strings.Contains(output.Body, "Total: 9") || !strings.Contains(output.Body, "Samples: 4") || !strings.Contains(output.Body, "Omitted: 5") {
		t.Fatalf("default digest output=%q err=%v", output.Body, err)
	}
}
