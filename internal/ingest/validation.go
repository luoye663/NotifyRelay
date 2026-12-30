package ingest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

func Normalize(input MessageInput, now time.Time) (Normalized, error) {
	return NormalizeRequest(input, Options{}, now)
}

func NormalizeRequest(input MessageInput, options Options, now time.Time) (Normalized, error) {
	return normalizeRequest(input, options, now, nil, true)
}

// PostgreSQL 的文本列不接受零字节。入口统一拒绝，避免幂等键和入库内容不一致。
func validText(value string) bool {
	return utf8.ValidString(value) && !strings.ContainsRune(value, '\x00')
}

func normalizeRequest(input MessageInput, options Options, now time.Time, resolveChannel func(string) (string, error), hashContent bool) (Normalized, error) {
	if !validText(input.Title) || utf8.RuneCountInString(input.Title) > 256 {
		return Normalized{}, validation("title")
	}
	if input.Content == "" || !validText(input.Content) || len(input.Content) > 64<<10 {
		return Normalized{}, validation("content")
	}
	if input.ContentFormat == "" {
		input.ContentFormat = "text"
	}
	if !slices.Contains([]string{"text", "markdown"}, input.ContentFormat) {
		return Normalized{}, validation("content_format")
	}
	if input.Level == "" {
		input.Level = "info"
	}
	if !slices.Contains([]string{"debug", "info", "success", "warning", "error", "critical"}, input.Level) {
		return Normalized{}, validation("level")
	}
	if !validText(input.Source) || !validText(input.RouteKey) || utf8.RuneCountInString(input.Source) > 256 || utf8.RuneCountInString(input.RouteKey) > 256 {
		return Normalized{}, validation("source or route_key")
	}
	input.GroupKey = strings.TrimSpace(input.GroupKey)
	if !utf8.ValidString(input.GroupKey) || utf8.RuneCountInString(input.GroupKey) > 128 || strings.ContainsAny(input.GroupKey, "\x00\r\n") {
		return Normalized{}, validation("group_key")
	}
	if input.URL != "" {
		if len(input.URL) > 2048 {
			return Normalized{}, validation("url")
		}
		parsed, err := url.ParseRequestURI(input.URL)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil {
			return Normalized{}, validation("url")
		}
	}
	if len(input.Tags) > 32 {
		return Normalized{}, validation("tags")
	}
	seen := map[string]bool{}
	tags := make([]string, 0, len(input.Tags))
	for _, tag := range input.Tags {
		if !validText(tag) || utf8.RuneCountInString(tag) > 64 {
			return Normalized{}, validation("tags")
		}
		if !seen[tag] {
			seen[tag] = true
			tags = append(tags, tag)
		}
	}
	input.Tags = tags
	if input.Metadata == nil {
		input.Metadata = map[string]any{}
	}
	metadata, err := json.Marshal(input.Metadata)
	if err != nil || len(metadata) > 32<<10 || jsonDepth(input.Metadata) > 8 {
		return Normalized{}, validation("metadata")
	}
	if len(input.IdempotencyKey) > 256 || !validText(input.IdempotencyKey) || strings.ContainsAny(input.IdempotencyKey, "\r\n") {
		return Normalized{}, validation("idempotency_key")
	}
	channels := make([]string, 0, len(input.ChannelIDs))
	seen = map[string]bool{}
	for _, id := range input.ChannelIDs {
		id = strings.TrimSpace(id)
		if id == "" || len(id) > 128 || !validText(id) {
			return Normalized{}, validation("channel_ids")
		}
		// 先将短 ID 还原成系统 ID，保证两种写法混用时只投递一次，重试也能命中原幂等记录。
		if resolveChannel != nil {
			id, err = resolveChannel(id)
			if err != nil {
				return Normalized{}, err
			}
		}
		if !seen[id] {
			seen[id] = true
			channels = append(channels, id)
		}
	}
	input.ChannelIDs = channels
	scheduled := now
	if input.ScheduledAt != nil {
		scheduled = input.ScheduledAt.UTC()
		if scheduled.After(now.Add(30 * 24 * time.Hour)) {
			return Normalized{}, validation("scheduled_at")
		}
	}
	if input.ExpiresAt != nil {
		expires := input.ExpiresAt.UTC()
		input.ExpiresAt = &expires
		if !expires.After(scheduled) {
			return Normalized{}, validation("expires_at")
		}
	}
	if input.ScheduledAt != nil {
		input.ScheduledAt = &scheduled
	}
	effectiveAlso := options.AlsoApplyRoutes
	if input.AlsoApplyRoutes != nil {
		effectiveAlso = *input.AlsoApplyRoutes
	}
	normalized := Normalized{MessageInput: input, MetadataJSON: string(metadata), AlsoApplyRoutes: effectiveAlso, Scheduled: scheduled, Created: now}
	// 无幂等键的实际写入不需要计算摘要。对外的规范化接口仍返回完整摘要。
	if !hashContent {
		return normalized, nil
	}
	raw, err := canonical(normalized, Options{AlsoApplyRoutes: effectiveAlso})
	if err != nil {
		return Normalized{}, err
	}
	hash := sha256.Sum256(raw)
	normalized.IdempotencyHash = hex.EncodeToString(hash[:])
	return normalized, nil
}

func canonical(value Normalized, options Options) ([]byte, error) {
	copy := struct {
		Title, Content, ContentFormat, Level, Source, RouteKey, URL string
		Tags                                                        []string
		Metadata                                                    map[string]any
		ScheduledAt                                                 *int64
		ExpiresAt                                                   *int64
		ChannelIDs                                                  []string
		AlsoApplyRoutes                                             bool `json:",omitempty"`
		// 空键省略，确保升级之前的幂等请求仍能命中。
		GroupKey string `json:",omitempty"`
	}{value.Title, value.Content, value.ContentFormat, value.Level, value.Source, value.RouteKey, value.URL, value.Tags, value.Metadata, nil, nil, value.ChannelIDs, options.AlsoApplyRoutes, value.GroupKey}
	if value.MessageInput.ScheduledAt != nil {
		v := value.MessageInput.ScheduledAt.UnixMilli()
		copy.ScheduledAt = &v
	}
	if value.ExpiresAt != nil {
		v := value.ExpiresAt.UnixMilli()
		copy.ExpiresAt = &v
	}
	return json.Marshal(copy)
}
func jsonDepth(value any) int {
	switch typed := value.(type) {
	case map[string]any:
		maxDepth := 1
		for _, child := range typed {
			maxDepth = max(maxDepth, 1+jsonDepth(child))
		}
		return maxDepth
	case []any:
		maxDepth := 1
		for _, child := range typed {
			maxDepth = max(maxDepth, 1+jsonDepth(child))
		}
		return maxDepth
	default:
		return 0
	}
}
func validation(field string) error { return fmt.Errorf("%w: %s", ErrValidation, field) }
