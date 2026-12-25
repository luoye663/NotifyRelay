package public

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/luoye663/NotifyRelay/internal/httpapi/response"
	"github.com/luoye663/NotifyRelay/internal/ingest"
)

type messageV2 struct {
	ingest.MessageInput
	TargetMode json.RawMessage `json:"target_mode"`
	// 覆盖内嵌的 v1 字段，即使显式传 null 也要拒绝，防止调用方误以为旧开关生效。
	LegacyRoutes json.RawMessage `json:"also_apply_routes"`
}

func decodeJSONV2(w http.ResponseWriter, r *http.Request, request any) bool {
	if r.URL.RawQuery != "" {
		response.Error(w, r, http.StatusBadRequest, "INVALID_QUERY", "v2 JSON 请求的投递参数须放在每条消息中", nil)
		return false
	}
	return decode(w, r, request)
}

func (m *messageV2) input(w http.ResponseWriter, r *http.Request, index int) (ingest.MessageInput, bool) {
	fail := func(status int, code, field, reason string) (ingest.MessageInput, bool) {
		if index >= 0 {
			field = "messages[" + strconv.Itoa(index) + "]." + field
		}
		response.Error(w, r, status, code, reason, map[string]string{"field": field})
		return ingest.MessageInput{}, false
	}
	if m.LegacyRoutes != nil {
		return fail(http.StatusBadRequest, "INVALID_JSON", "also_apply_routes", "v2 请使用 target_mode 指定投递方式")
	}
	input := m.MessageInput
	hasChannels := len(input.ChannelIDs) > 0
	// 先判断调用方显式指定的目标。令牌默认路由键稍后填充，不能让普通直发产生歧义。
	if m.TargetMode == nil {
		if hasChannels && strings.TrimSpace(input.RouteKey) != "" {
			return fail(http.StatusUnprocessableEntity, "VALIDATION_FAILED", "target_mode", "同时指定 route_key 和 channel_ids 时，请选择 direct 或 both")
		}
		return input, true
	}
	var mode string
	if err := json.Unmarshal(m.TargetMode, &mode); err != nil {
		return fail(http.StatusBadRequest, "INVALID_JSON", "target_mode", "target_mode 必须是字符串")
	}
	switch mode {
	case "routes":
		if hasChannels {
			return fail(http.StatusUnprocessableEntity, "VALIDATION_FAILED", "channel_ids", "routes 模式不能指定直发通道")
		}
	case "direct", "both":
		if !hasChannels {
			return fail(http.StatusUnprocessableEntity, "VALIDATION_FAILED", "channel_ids", "direct 和 both 模式需要指定直发通道")
		}
		// 复用原有权限检查和幂等内容，保证等价的跨版本重试命中同一条消息。
		input.AlsoApplyRoutes = new(mode == "both")
	default:
		return fail(http.StatusUnprocessableEntity, "VALIDATION_FAILED", "target_mode", "target_mode 仅支持 routes、direct 或 both")
	}
	return input, true
}
