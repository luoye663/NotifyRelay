package observability

import (
	"context"
	"log/slog"
	"regexp"
	"strings"
)

const redacted = "[REDACTED]"

var (
	sensitiveKeys      = []string{"authorization", "password", "secret", "signature", "token", "api_key", "apikey"}
	apiTokenPattern    = regexp.MustCompile(`nr_live_[A-Za-z0-9_-]+`)
	querySecretPattern = regexp.MustCompile(`(?i)([?&](?:key|token|secret|signature|password)=)[^&#\s]+`)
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
	key := strings.ToLower(attribute.Key)
	for _, sensitive := range sensitiveKeys {
		if key == sensitive || strings.HasSuffix(key, "_"+sensitive) {
			return slog.String(attribute.Key, redacted)
		}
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
		if err, ok := attribute.Value.Any().(error); ok {
			return slog.String(attribute.Key, RedactString(err.Error()))
		}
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
	return querySecretPattern.ReplaceAllString(value, "${1}"+redacted)
}
