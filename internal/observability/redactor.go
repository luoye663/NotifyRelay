package observability

import (
	"context"
	"log/slog"
	"net/url"
	"reflect"
	"regexp"
	"strings"
)

const redacted = "[REDACTED]"

var (
	sensitiveKeys      = []string{"authorization", "password", "passwd", "secret", "signature", "token", "credential", "cookie", "setcookie", "apikey", "accesskey", "privatekey", "proxyurl", "webhookurl", "boturl", "smtpusername"}
	apiTokenPattern    = regexp.MustCompile(`nr_live_[A-Za-z0-9_-]+`)
	botTokenPattern    = regexp.MustCompile(`\b[0-9]{6,}:[A-Za-z0-9_-]{20,}\b`)
	querySecretPattern = regexp.MustCompile(`(?i)([?&][^=&#\s]*(?:key|token|secret|signature|password|passwd|credential)[^=&#\s]*=)[^&#\s]+`)
	urlPattern         = regexp.MustCompile(`https?://[^\s"'<>]+`)
	operationPattern   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]*$`)
)

type redactingHandler struct{ slog.Handler }

func (h redactingHandler) Handle(ctx context.Context, record slog.Record) error {
	redactedRecord := slog.NewRecord(record.Time, record.Level, record.Message, record.PC)
	record.Attrs(func(attribute slog.Attr) bool {
		redactedRecord.AddAttrs(redactAttr(attribute))
		return true
	})
	return h.Handler.Handle(ctx, redactedRecord)
}

func (h redactingHandler) WithAttrs(attributes []slog.Attr) slog.Handler {
	result := make([]slog.Attr, len(attributes))
	for index, attribute := range attributes {
		result[index] = redactAttr(attribute)
	}
	return redactingHandler{Handler: h.Handler.WithAttrs(result)}
}

func (h redactingHandler) WithGroup(name string) slog.Handler {
	return redactingHandler{Handler: h.Handler.WithGroup(name)}
}

func redactAttr(attribute slog.Attr) slog.Attr {
	attribute.Value = attribute.Value.Resolve()
	if sensitiveKey(attribute.Key) {
		return slog.String(attribute.Key, redacted)
	}
	if attribute.Value.Kind() == slog.KindString {
		return slog.String(attribute.Key, RedactString(attribute.Value.String()))
	}
	if attribute.Value.Kind() == slog.KindGroup {
		group := attribute.Value.Group()
		for index := range group {
			group[index] = redactAttr(group[index])
		}
		return slog.Group(attribute.Key, attrsToAny(group)...)
	}
	if attribute.Value.Kind() == slog.KindAny {
		return slog.Any(attribute.Key, redactAny(attribute.Value.Any(), 0))
	}
	return attribute
}

func attrsToAny(attributes []slog.Attr) []any {
	result := make([]any, len(attributes))
	for index := range attributes {
		result[index] = attributes[index]
	}
	return result
}

func RedactString(value string) string {
	value = apiTokenPattern.ReplaceAllString(value, redacted)
	value = botTokenPattern.ReplaceAllString(value, redacted)
	value = querySecretPattern.ReplaceAllString(value, "${1}"+redacted)
	return urlPattern.ReplaceAllStringFunc(value, safeURL)
}

func sensitiveKey(key string) bool {
	normalized := strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + ('a' - 'A')
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return r
		}
		return -1
	}, key)
	for _, sensitive := range sensitiveKeys {
		if strings.Contains(normalized, sensitive) {
			return true
		}
	}
	return false
}

func redactAny(value any, depth int) any {
	if value == nil {
		return value
	}
	if depth > 8 {
		return redacted
	}
	if err, ok := value.(error); ok {
		return RedactString(err.Error())
	}
	if text, ok := value.(string); ok {
		return RedactString(text)
	}
	item := reflect.ValueOf(value)
	if item.Kind() == reflect.Pointer {
		if item.IsNil() {
			return nil
		}
		return redactAny(item.Elem().Interface(), depth+1)
	}
	switch item.Kind() {
	case reflect.Map:
		result := map[string]any{}
		iterator := item.MapRange()
		for iterator.Next() {
			key := strings.TrimSpace(toString(iterator.Key().Interface()))
			if sensitiveKey(key) {
				result[key] = redacted
			} else {
				result[key] = redactAny(iterator.Value().Interface(), depth+1)
			}
		}
		return result
	case reflect.Slice, reflect.Array:
		result := make([]any, item.Len())
		for index := 0; index < item.Len(); index++ {
			result[index] = redactAny(item.Index(index).Interface(), depth+1)
		}
		return result
	case reflect.Struct:
		result := map[string]any{}
		typeInfo := item.Type()
		for index := 0; index < item.NumField(); index++ {
			field := typeInfo.Field(index)
			if !field.IsExported() {
				continue
			}
			name := strings.Split(field.Tag.Get("json"), ",")[0]
			if name == "" {
				name = field.Name
			}
			if name == "-" {
				continue
			}
			if sensitiveKey(name) {
				result[name] = redacted
			} else {
				result[name] = redactAny(item.Field(index).Interface(), depth+1)
			}
		}
		return result
	default:
		return value
	}
}

func safeURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return redacted
	}
	operation := ""
	parts := strings.Split(strings.Trim(parsed.EscapedPath(), "/"), "/")
	if len(parts) > 0 {
		candidate, unescapeErr := url.PathUnescape(parts[len(parts)-1])
		if unescapeErr == nil && len(candidate) <= 64 && !sensitiveKey(candidate) && operationPattern.MatchString(candidate) {
			operation = "/" + candidate
		}
	}
	return strings.ToLower(parsed.Scheme) + "://" + parsed.Host + operation
}

func toString(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return "field"
}
