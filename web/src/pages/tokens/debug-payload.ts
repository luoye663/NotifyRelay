import { tr } from "@/i18n";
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
    return tr("tokens.simplePushSupportsOnlyTitleContent");
  if (new Set(params.keys()).size !== params.size)
    return tr("tokens.duplicateSimplePushParametersAreNot");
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

// 调试器的必填模式额外保留用户指定的路由键。使用白名单，避免手写扩展字段随请求发出。
export function requiredPayload(
  text: string,
  simple: boolean,
  batch: boolean,
  version: ApiVersion,
): string | null {
  const parsed = readDebugPayload(text, simple, batch, version);
  if (!parsed) return null;
  if (!text.trim()) return text;
  // 只编辑允许字段时保留缩进、参数顺序及光标位置。
  const matchesBatch =
    !batch ||
    (Object.keys(parsed.body).length === (version === "v1" ? 2 : 1) &&
      (version === "v2" || parsed.body.atomic === true));
  if (
    matchesBatch &&
    parsed.messages.every((message) =>
      Object.keys(message).every(
        (key) => key === "content" || key === "route_key",
      ),
    )
  )
    return text;
  const messages = parsed.messages.map(({ content, route_key }) => ({
    ...(content && { content }),
    ...(route_key && { route_key }),
  }));
  if (simple) return new URLSearchParams(messages[0]).toString();
  const body = batch
    ? { ...(version === "v1" && { atomic: true }), messages }
    : messages[0];
  return JSON.stringify(body, null, 2);
}

export function syncRouteMode(message: DebugMessage, version: ApiVersion) {
  if (version !== "v2" || !message.channel_ids?.length) return;
  if (message.route_key?.trim() && !message.target_mode)
    message.target_mode = "direct";
  else if (!message.route_key?.trim() && message.target_mode === "direct")
    delete message.target_mode;
}

// 批量原文没有稳定的消息 ID。先按正文和路由键识别移动过的条目，再按原位置
// 合并就地编辑。增删时无法唯一匹配的条目不继承旧通道，避免把通知发给错误的目标。
function matchBatchDrafts(previous: DebugMessage[], edited: DebugMessage[]) {
  const key = (item: DebugMessage) =>
    JSON.stringify([item.content ?? "", item.route_key ?? ""]);
  const byKey = new Map<string, DebugMessage | undefined>();
  for (const item of previous) {
    const id = key(item);
    byKey.set(id, byKey.has(id) ? undefined : item);
  }
  const editedKeys = edited.map(key);
  const seen = new Set<string>();
  for (const id of editedKeys) {
    if (seen.has(id)) byKey.delete(id);
    seen.add(id);
  }
  const matches = editedKeys.map((id) => byKey.get(id));
  if (previous.length !== edited.length) return matches;
  const used = new Set(matches);
  return matches.map(
    (match, index) =>
      match ?? (used.has(previous[index]) ? undefined : previous[index]),
  );
}

// 在必填模式手改原文时，将正文和路由键写回完整草稿，保留暂未发送的选填项。
export function mergeRequiredPayload(
  original: string,
  text: string,
  simple: boolean,
  batch: boolean,
  version: ApiVersion,
): string | null {
  const edited = readDebugPayload(text, simple, batch, version);
  if (!edited) return null;
  const previous = readDebugPayload(original, simple, batch, version);
  if (!previous) return text;
  const drafts = batch
    ? matchBatchDrafts(previous.messages, edited.messages)
    : previous.messages;
  const messages = edited.messages.map((item, index) => {
    const before = drafts[index];
    const merged = { ...before };
    delete merged.content;
    delete merged.route_key;
    const next = { ...merged, ...item };
    if (before?.route_key !== next.route_key) syncRouteMode(next, version);
    return next;
  });
  if (simple) {
    const params = new URLSearchParams();
    for (const [key, value] of Object.entries(messages[0])) {
      if (typeof value === "string" && value) params.set(key, value);
    }
    return params.toString();
  }
  const body = batch
    ? { ...previous.body, ...edited.body, messages }
    : messages[0];
  return JSON.stringify(body, null, 2);
}

export function targetError(message: DebugMessage) {
  const direct = !!message.channel_ids?.length;
  if (direct && message.route_key?.trim() && !message.target_mode)
    return tr("tokens.selectDirectOrBothWhenSpecifying");
  if (direct && message.target_mode === "routes")
    return tr("tokens.routesModeCannotSpecifyDirectChannels");
  if (
    !direct &&
    (message.target_mode === "direct" || message.target_mode === "both")
  )
    return tr("tokens.directOrBothRequiresAChannel");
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
    return tr("tokens.invalidJsonBody");
  }
  if (!isObject(body)) return tr("tokens.jsonBodyMustBeAnObject");
  if (
    batch &&
    (version === "v1" || body.atomic !== undefined) &&
    body.atomic !== true
  )
    return tr("tokens.batchAtomicMustBeTrue");
  const messages = batch ? body.messages : [body];
  if (!Array.isArray(messages) || !messages.length || messages.length > 500)
    return tr("tokens.aBatchMustContainMessages");
  for (const [index, message] of messages.entries()) {
    const prefix = batch ? tr("tokens.message", { value1: index + 1 }) : "";
    if (typeof message?.content !== "string" || !message.content)
      return prefix + tr("tokens.fieldContentIsRequired");
    if (new TextEncoder().encode(message.content).length > 65536)
      return prefix + tr("tokens.bodyExceedsKib");
    if (
      !batch &&
      headerKey.trim() &&
      typeof message.idempotency_key === "string" &&
      message.idempotency_key.trim() &&
      message.idempotency_key.trim() !== headerKey.trim()
    )
      return tr("tokens.idempotencyKeyHeaderMustMatchIdempotency");
    if (version === "v2" && editableMessage(message, version)) {
      const error = targetError(message);
      if (error) return prefix + error;
    }
  }
  return "";
}
