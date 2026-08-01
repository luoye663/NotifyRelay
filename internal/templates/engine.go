// Package templates implements safe message template compilation and rendering.
package templates

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	htmltemplate "html/template"
	"regexp"
	"strconv"
	"strings"
	"sync"
	texttemplate "text/template"
	"time"

	"github.com/yourname/notifyrelay/internal/providers"
)

const HardOutputBytes = 1 << 20

var locationPattern = regexp.MustCompile(`template: [^:]+:(\d+):(\d+):\s*`)

type TemplateMessage struct {
	ID            string         `json:"id"`
	Title         string         `json:"title"`
	Content       string         `json:"content"`
	ContentFormat string         `json:"content_format"`
	Level         string         `json:"level"`
	Source        string         `json:"source"`
	RouteKey      string         `json:"route_key"`
	URL           string         `json:"url"`
	Tags          []string       `json:"tags"`
	Metadata      map[string]any `json:"metadata"`
	CreatedAt     time.Time      `json:"created_at"`
	ScheduledAt   time.Time      `json:"scheduled_at"`
}

type DigestContext struct {
	Key                     string
	WindowStart, WindowEnd  time.Time
	TotalCount, StoredCount int
	DroppedCount            int
	Items                   []TemplateMessage
}

type Draft struct {
	Format              string            `json:"format"`
	SubjectTemplate     string            `json:"subject_template"`
	TitleTemplate       string            `json:"title_template"`
	BodyTemplate        string            `json:"body_template"`
	ExtraTemplateFields map[string]string `json:"extra_template_fields"`
}

type compiled struct {
	html    bool
	subject any
	title   any
	body    any
	extra   map[string]any
}

type Engine struct {
	mu       sync.RWMutex
	cache    map[string]*compiled
	location *time.Location
}

func NewEngine(location *time.Location) *Engine {
	if location == nil {
		location = time.UTC
	}
	return &Engine{cache: map[string]*compiled{}, location: location}
}

func (e *Engine) Compile(id string, version int, draft Draft) (*compiled, error) {
	raw, _ := json.Marshal(draft)
	key := fmt.Sprintf("%s:%d:%x", id, version, raw)
	e.mu.RLock()
	item := e.cache[key]
	e.mu.RUnlock()
	if item != nil {
		return item, nil
	}
	item = &compiled{html: draft.Format == "html", extra: map[string]any{}}
	var err error
	if item.subject, err = e.parse("subject", draft.SubjectTemplate, item.html); err != nil {
		return nil, sanitize(err)
	}
	if item.title, err = e.parse("title", draft.TitleTemplate, item.html); err != nil {
		return nil, sanitize(err)
	}
	if item.body, err = e.parse("body", draft.BodyTemplate, item.html); err != nil {
		return nil, sanitize(err)
	}
	for key, source := range draft.ExtraTemplateFields {
		if strings.TrimSpace(key) == "" {
			return nil, errors.New("template: extra field name is empty")
		}
		item.extra[key], err = e.parse("extra."+key, source, item.html)
		if err != nil {
			return nil, sanitize(err)
		}
	}
	e.mu.Lock()
	if existing := e.cache[key]; existing != nil {
		item = existing
	} else {
		e.cache[key] = item
	}
	e.mu.Unlock()
	return item, nil
}

func (e *Engine) Render(id string, version int, draft Draft, message TemplateMessage) (providers.TemplateOutput, error) {
	item, err := e.Compile(id, version, draft)
	if err != nil {
		return providers.TemplateOutput{}, err
	}
	output := providers.TemplateOutput{Format: draft.Format, Extra: map[string]string{}}
	if output.Subject, err = e.execute(item.subject, item.html, message, &message); err != nil {
		return output, sanitize(err)
	}
	if output.Title, err = e.execute(item.title, item.html, message, &message); err != nil {
		return output, sanitize(err)
	}
	if output.Body, err = e.execute(item.body, item.html, message, &message); err != nil {
		return output, sanitize(err)
	}
	for key, tmpl := range item.extra {
		output.Extra[key], err = e.execute(tmpl, item.html, message, &message)
		if err != nil {
			return output, sanitize(err)
		}
	}
	raw, _ := json.Marshal(output)
	if len(raw) > HardOutputBytes {
		return output, fmt.Errorf("template output exceeds hard limit of %d bytes", HardOutputBytes)
	}
	if requiresJSON(draft.Format) && !json.Valid([]byte(output.Body)) {
		return output, errors.New("template: line 1 column 1: rendered body is invalid JSON")
	}
	return output, nil
}

func (e *Engine) RenderDigest(id string, version int, draft Draft, digest DigestContext) (providers.TemplateOutput, error) {
	item, err := e.Compile(id, version, draft)
	if err != nil {
		return providers.TemplateOutput{}, err
	}
	output := providers.TemplateOutput{Format: draft.Format, Extra: map[string]string{}}
	if output.Subject, err = e.execute(item.subject, item.html, digest, nil); err != nil {
		return output, sanitize(err)
	}
	if output.Title, err = e.execute(item.title, item.html, digest, nil); err != nil {
		return output, sanitize(err)
	}
	if output.Body, err = e.execute(item.body, item.html, digest, nil); err != nil {
		return output, sanitize(err)
	}
	for key, tmpl := range item.extra {
		output.Extra[key], err = e.execute(tmpl, item.html, digest, nil)
		if err != nil {
			return output, sanitize(err)
		}
	}
	raw, _ := json.Marshal(output)
	if len(raw) > HardOutputBytes {
		return output, fmt.Errorf("template output exceeds hard limit of %d bytes", HardOutputBytes)
	}
	return output, nil
}

func (e *Engine) parse(name, source string, html bool) (any, error) {
	if source == "" {
		return nil, nil
	}
	if html {
		return htmltemplate.New(name).Option("missingkey=error").Funcs(htmltemplate.FuncMap(e.baseFuncs(nil))).Parse(source)
	}
	return texttemplate.New(name).Option("missingkey=error").Funcs(texttemplate.FuncMap(e.baseFuncs(nil))).Parse(source)
}

func (e *Engine) execute(value any, html bool, data any, message *TemplateMessage) (string, error) {
	if value == nil {
		return "", nil
	}
	var buffer bytes.Buffer
	funcs := e.baseFuncs(message)
	if html {
		clone, err := value.(*htmltemplate.Template).Clone()
		if err != nil {
			return "", err
		}
		clone = clone.Funcs(htmltemplate.FuncMap(funcs))
		if err := clone.Execute(&buffer, data); err != nil {
			return "", err
		}
	} else {
		clone, err := value.(*texttemplate.Template).Clone()
		if err != nil {
			return "", err
		}
		clone = clone.Funcs(texttemplate.FuncMap(funcs))
		if err := clone.Execute(&buffer, data); err != nil {
			return "", err
		}
	}
	if buffer.Len() > HardOutputBytes {
		return "", fmt.Errorf("template output exceeds hard limit of %d bytes", HardOutputBytes)
	}
	return buffer.String(), nil
}

func (e *Engine) baseFuncs(message *TemplateMessage) map[string]any {
	return map[string]any{
		"default": func(fallback, value any) any {
			if value == nil || fmt.Sprint(value) == "" {
				return fallback
			}
			return value
		},
		"join": strings.Join, "upper": strings.ToUpper, "lower": strings.ToLower, "trim": strings.TrimSpace,
		"truncate": func(n int, value string) string {
			chars := []rune(value)
			if n < 0 {
				n = 0
			}
			if len(chars) > n {
				return string(chars[:n])
			}
			return value
		},
		"json": func(value any) (string, error) { raw, err := json.Marshal(value); return string(raw), err },
		"indent": func(n int, value string) string {
			prefix := strings.Repeat(" ", max(0, n))
			return prefix + strings.ReplaceAll(value, "\n", "\n"+prefix)
		},
		"date":      func(layout string, value time.Time) string { return value.Format(layout) },
		"localTime": func(value time.Time) time.Time { return value.In(e.location) },
		"escapeHTML": func(value string) htmltemplate.HTML {
			return htmltemplate.HTML(htmltemplate.HTMLEscapeString(value))
		},
		"escapeMarkdownV2": escapeMarkdownV2,
		"escapeJSON":       func(value string) string { quoted := strconv.Quote(value); return quoted[1 : len(quoted)-1] },
		"metadata": func(path string) any {
			if message == nil {
				return nil
			}
			return metadata(message.Metadata, path)
		},
		"hasTag": func(tag string) bool {
			if message == nil {
				return false
			}
			for _, item := range message.Tags {
				if item == tag {
					return true
				}
			}
			return false
		},
	}
}

func metadata(values map[string]any, path string) any {
	parts := strings.Split(path, ".")
	if path == "" || len(parts) > 8 {
		return nil
	}
	var current any = values
	for _, part := range parts {
		object, ok := current.(map[string]any)
		if !ok || part == "" {
			return nil
		}
		current, ok = object[part]
		if !ok {
			return nil
		}
	}
	return current
}

func escapeMarkdownV2(value string) string {
	replacer := strings.NewReplacer("\\", `\\`, "_", `\_`, "*", `\*`, "[", `\[`, "]", `\]`, "(", `\(`, ")", `\)`, "~", `\~`, "`", "\\`", ">", `\>`, "#", `\#`, "+", `\+`, "-", `\-`, "=", `\=`, "|", `\|`, "{", `\{`, "}", `\}`, ".", `\.`, "!", `\!`)
	return replacer.Replace(value)
}

func requiresJSON(format string) bool {
	return format == "json" || format == "card" || format == "post"
}

func sanitize(err error) error {
	message := locationPattern.ReplaceAllString(err.Error(), "template: line $1 column $2: ")
	return errors.New(message)
}
