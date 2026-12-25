export type ApiVersion = "v1" | "v2";

export interface DebugMessage {
  title?: string;
  content?: string;
  content_format?: string;
  level?: string;
  source?: string;
  route_key?: string;
  group_key?: string;
  url?: string;
  tags?: string[];
  metadata?: Record<string, unknown>;
  idempotency_key?: string;
  scheduled_at?: string;
  expires_at?: string;
  channel_ids?: string[];
  also_apply_routes?: boolean;
  target_mode?: "routes" | "direct" | "both";
}

export interface FieldDraft {
  tags?: string;
  metadata?: string;
}

const simpleKeys = new Set(["title", "content", "route_key", "group_key"]);

function isObject(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === "object" && !Array.isArray(value);
}

// 表单修改会重新序列化整个请求，遇到无法精确表示的整数时保留原文供手工调试。
function parseEditableJSON(text: string) {
  return JSON.parse(text, (_, value: unknown) => {
    if (
      typeof value === "number" &&
      (!Number.isFinite(value) ||
        (Number.isInteger(value) && !Number.isSafeInteger(value)))
    ) {
      throw new Error("unsafe number");
    }
    return value;
  });
}

export function parseMetadata(text: string) {
  try {
    const value = parseEditableJSON(text);
    return isObject(value) ? value : null;
  } catch {
    return null;
  }
}

export function simpleError(params: URLSearchParams) {
  if ([...params.keys()].some((key) => !simpleKeys.has(key)))
    return "简化推送只支持 title、content、route_key 和 group_key";
  if (new Set(params.keys()).size !== params.size)
    return "简化推送不能重复传入同一参数";
  return "";
}

function editableMessage(
  value: unknown,
  version: ApiVersion,
): value is DebugMessage {
  if (!isObject(value)) return false;
  for (const key of [
    "title",
    "content",
    "content_format",
    "level",
    "source",
    "route_key",
    "group_key",
    "url",
    "idempotency_key",
    "scheduled_at",
    "expires_at",
  ]) {
    if (value[key] !== undefined && typeof value[key] !== "string")
      return false;
  }
  for (const list of [value.tags, value.channel_ids]) {
    if (
      list !== undefined &&
      (!Array.isArray(list) || !list.every((item) => typeof item === "string"))
    )
      return false;
  }
  if (value.metadata !== undefined && !isObject(value.metadata)) return false;
  return version === "v2"
    ? value.also_apply_routes === undefined &&
        (value.target_mode === undefined ||
          value.target_mode === "routes" ||
          value.target_mode === "direct" ||
          value.target_mode === "both")
    : value.target_mode === undefined &&
        (value.also_apply_routes === undefined ||
          typeof value.also_apply_routes === "boolean");
}

export function readDebugPayload(
  payload: string,
  simple: boolean,
  batch: boolean,
  version: ApiVersion,
): { body: Record<string, unknown>; messages: DebugMessage[] } | null {
  try {
    if (simple) {
      const params = new URLSearchParams(payload);
      if (simpleError(params)) return null;
      return { body: {}, messages: [Object.fromEntries(params)] };
    }
    // 允许清空原文后直接用表单重新填写。首次编辑前仍保留空白原文。
    if (!payload.trim())
      return {
        body: batch && version === "v1" ? { atomic: true } : {},
        messages: [{}],
      };
    const body = parseEditableJSON(payload);
    if (!isObject(body)) return null;
    const messages = batch ? body.messages : [body];
    if (
      !Array.isArray(messages) ||
      !messages.length ||
      !messages.every((m): m is DebugMessage => editableMessage(m, version))
    )
      return null;
    return { body, messages };
  } catch {
    return null;
  }
}

export function targetError(message: DebugMessage) {
  const direct = !!message.channel_ids?.length;
  if (direct && message.route_key?.trim() && !message.target_mode)
    return "同时指定路由键和通道时，请选择 direct 或 both";
  if (direct && message.target_mode === "routes")
    return "routes 模式不能指定直发通道";
  if (
    !direct &&
    (message.target_mode === "direct" || message.target_mode === "both")
  )
    return "direct 或 both 模式必须选择通道";
  return "";
}

export function jsonError(
  payload: string,
  batch: boolean,
  version: ApiVersion,
  headerKey: string,
) {
  let body;
  try {
    body = JSON.parse(payload);
  } catch {
    return "JSON 正文格式不正确";
  }
  if (!isObject(body)) return "JSON 正文必须是对象";
  if (
    batch &&
    (version === "v1" || body.atomic !== undefined) &&
    body.atomic !== true
  )
    return "批量请求的 atomic 必须为 true";
  const messages = batch ? body.messages : [body];
  if (!Array.isArray(messages) || !messages.length || messages.length > 500)
    return "批量请求须包含 1–500 条消息";
  for (const [index, message] of messages.entries()) {
    const prefix = batch ? `第 ${index + 1} 条消息 · ` : "";
    if (typeof message?.content !== "string" || !message.content)
      return prefix + "正文 content 必填";
    if (new TextEncoder().encode(message.content).length > 65536)
      return prefix + "正文超过 64 KiB";
    if (
      !batch &&
      headerKey.trim() &&
      typeof message.idempotency_key === "string" &&
      message.idempotency_key.trim() &&
      message.idempotency_key.trim() !== headerKey.trim()
    )
      return "请求头 Idempotency-Key 和正文 idempotency_key 须一致";
    if (version === "v2" && editableMessage(message, version)) {
      const error = targetError(message);
      if (error) return prefix + error;
    }
  }
  return "";
}
