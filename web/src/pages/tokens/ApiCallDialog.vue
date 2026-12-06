<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import {
  Check,
  Copy,
  Eye,
  EyeOff,
  Play,
  RotateCcw,
  Trash2,
  X,
} from "lucide-vue-next";

export type APICallEndpoint = {
  id:
    | "simple-post"
    | "simple-get"
    | "single"
    | "single-text"
    | "batch"
    | "status";
  method: "GET" | "POST";
  path: string;
  name: string;
  defaultPayload: string;
  payloadKind: "form" | "json" | "text" | "none";
};

const props = defineProps<{ endpoint: APICallEndpoint }>();
const emit = defineEmits<{ close: [] }>();

const tokenStorageKey = "notifyrelay_api_debug_token";
const paramsStorageKey = `notifyrelay_api_debug_params:${props.endpoint.id}`;

type StoredParams = {
  payload: string;
  messageID: string;
  idempotencyKey: string;
  alsoApplyRoutes: boolean;
  title?: string;
  routeKey?: string;
  level?: string;
  source?: string;
  contentFormat?: string;
};

function storedToken() {
  try {
    return globalThis.sessionStorage?.getItem(tokenStorageKey) ?? "";
  } catch {
    return "";
  }
}

function storedParams(): StoredParams {
  const defaults: StoredParams = {
    payload: props.endpoint.defaultPayload,
    messageID: "",
    idempotencyKey: "",
    alsoApplyRoutes: false,
  };
  try {
    const raw = globalThis.sessionStorage?.getItem(paramsStorageKey);
    if (!raw) return defaults;
    const value = JSON.parse(raw) as Partial<StoredParams>;
    return {
      payload:
        typeof value.payload === "string" ? value.payload : defaults.payload,
      messageID:
        typeof value.messageID === "string"
          ? value.messageID
          : defaults.messageID,
      idempotencyKey:
        typeof value.idempotencyKey === "string"
          ? value.idempotencyKey
          : defaults.idempotencyKey,
      alsoApplyRoutes:
        typeof value.alsoApplyRoutes === "boolean"
          ? value.alsoApplyRoutes
          : defaults.alsoApplyRoutes,
      title: typeof value.title === "string" ? value.title : "",
      routeKey: typeof value.routeKey === "string" ? value.routeKey : "",
      level: typeof value.level === "string" ? value.level : "",
      source: typeof value.source === "string" ? value.source : "",
      contentFormat:
        typeof value.contentFormat === "string" ? value.contentFormat : "",
    };
  } catch {
    return defaults;
  }
}

const initialParams = storedParams();
const visible = ref(true);
const token = ref(storedToken());
const showToken = ref(false);
const payload = ref(initialParams.payload);
const messageID = ref(initialParams.messageID);
const idempotencyKey = ref(initialParams.idempotencyKey);
const alsoApplyRoutes = ref(initialParams.alsoApplyRoutes);
const title = ref(initialParams.title ?? "");
const routeKey = ref(initialParams.routeKey ?? "");
const level = ref(initialParams.level ?? "");
const source = ref(initialParams.source ?? "");
const contentFormat = ref(initialParams.contentFormat ?? "");
const busy = ref(false);
const error = ref("");
const result = ref<{
  status: number;
  statusText: string;
  elapsed: number;
  headers: string;
  body: string;
} | null>(null);
const copied = ref<"request" | "response" | "">("");
let controller: InstanceType<typeof globalThis.AbortController> | undefined;
let timer: number | undefined;

const supportsRoutes = computed(
  () => props.endpoint.id === "single" || props.endpoint.id === "batch",
);
const supportsIdempotency = computed(
  () => props.endpoint.id === "single" || props.endpoint.id === "single-text",
);
const supportsPlainTextParams = computed(
  () => props.endpoint.payloadKind === "text",
);
const payloadLabel = computed(() => {
  if (props.endpoint.id === "simple-get") return "查询参数";
  if (props.endpoint.payloadKind === "form") return "表单正文";
  if (props.endpoint.payloadKind === "text") return "纯文本正文";
  return "JSON 正文";
});

const resolvedPath = computed(() => {
  if (props.endpoint.id === "status") {
    return props.endpoint.path.replace(
      "{id}",
      encodeURIComponent(messageID.value.trim() || "{id}"),
    );
  }
  return props.endpoint.path;
});

const requestURL = computed(() => {
  const query = new globalThis.URLSearchParams();
  if (props.endpoint.id === "simple-get") {
    new globalThis.URLSearchParams(payload.value).forEach((value, key) =>
      query.append(key, value),
    );
  }
  if (supportsPlainTextParams.value) {
    if (title.value) query.set("title", title.value);
    if (routeKey.value.trim()) query.set("route_key", routeKey.value.trim());
    if (level.value) query.set("level", level.value);
    if (source.value.trim()) query.set("source", source.value.trim());
    if (contentFormat.value) query.set("content_format", contentFormat.value);
  }
  if (supportsRoutes.value && alsoApplyRoutes.value)
    query.set("also_apply_routes", "true");
  return `${resolvedPath.value}${query.size ? `?${query}` : ""}`;
});

const requestHeaders = computed(() => {
  const headers = [
    "Accept: application/json",
    "Authorization: Bearer ••••••••",
  ];
  if (props.endpoint.payloadKind === "json")
    headers.push("Content-Type: application/json");
  if (props.endpoint.payloadKind === "text")
    headers.push("Content-Type: text/plain; charset=utf-8");
  if (
    props.endpoint.payloadKind === "form" &&
    props.endpoint.id !== "simple-get"
  )
    headers.push("Content-Type: application/x-www-form-urlencoded");
  if (supportsIdempotency.value && idempotencyKey.value.trim())
    headers.push(`Idempotency-Key: ${idempotencyKey.value.trim()}`);
  return headers.join("\n");
});

const requestPreview = computed(() => {
  const lines = [
    `${props.endpoint.method} ${requestURL.value} HTTP/1.1`,
    requestHeaders.value,
  ];
  if (props.endpoint.method !== "GET" && props.endpoint.payloadKind !== "none")
    lines.push("", payload.value);
  return lines.join("\n");
});

const responsePreview = computed(() => {
  if (!result.value) return "尚未发起请求";
  return [
    `HTTP ${result.value.status} ${result.value.statusText}`.trim(),
    result.value.headers,
    "",
    result.value.body,
  ].join("\n");
});

function persistToken() {
  try {
    if (token.value)
      globalThis.sessionStorage?.setItem(tokenStorageKey, token.value);
    else globalThis.sessionStorage?.removeItem(tokenStorageKey);
  } catch {
    // Storage may be unavailable in privacy-restricted browser contexts.
  }
}

function persistParams() {
  try {
    const data: StoredParams = {
      payload: payload.value,
      messageID: messageID.value,
      idempotencyKey: idempotencyKey.value,
      alsoApplyRoutes: alsoApplyRoutes.value,
      ...(supportsPlainTextParams.value
        ? {
            title: title.value,
            routeKey: routeKey.value,
            level: level.value,
            source: source.value,
            contentFormat: contentFormat.value,
          }
        : {}),
    };
    globalThis.sessionStorage?.setItem(paramsStorageKey, JSON.stringify(data));
  } catch {
    // Storage may be unavailable or full in privacy-restricted browser contexts.
  }
}

function resetParams() {
  payload.value = props.endpoint.defaultPayload;
  messageID.value = "";
  idempotencyKey.value = "";
  alsoApplyRoutes.value = false;
  title.value = "";
  routeKey.value = "";
  level.value = "";
  source.value = "";
  contentFormat.value = "";
  error.value = "";
  result.value = null;
  try {
    globalThis.sessionStorage?.removeItem(paramsStorageKey);
  } catch {
    // Storage may be unavailable in privacy-restricted browser contexts.
  }
}

function clearToken() {
  token.value = "";
  showToken.value = false;
  persistToken();
}

function prettyBody(value: string) {
  if (!value) return "(空响应)";
  try {
    return JSON.stringify(JSON.parse(value), null, 2);
  } catch {
    return value;
  }
}

function validate() {
  if (!token.value.trim()) return "请输入 API Token";
  if (props.endpoint.id === "status" && !messageID.value.trim())
    return "请输入消息 ID";
  if (props.endpoint.payloadKind === "json") {
    try {
      const value = JSON.parse(payload.value);
      if (!value || Array.isArray(value) || typeof value !== "object")
        return "JSON 正文必须是对象";
    } catch {
      return "JSON 正文格式不正确";
    }
  }
  if (props.endpoint.payloadKind === "form") {
    const values = new globalThis.URLSearchParams(payload.value);
    if (!values.get("content")) return "表单参数 content 不能为空";
    if (
      [...values.keys()].some(
        (key) => !["title", "content", "route_key"].includes(key),
      )
    )
      return "表单只支持 title、content 和 route_key";
  }
  if (props.endpoint.payloadKind === "text" && !payload.value)
    return "纯文本正文不能为空";
  return "";
}

async function send() {
  error.value = validate();
  if (error.value) return;

  persistToken();
  result.value = null;
  busy.value = true;
  controller = new globalThis.AbortController();
  const started = globalThis.performance.now();
  timer = globalThis.setTimeout(() => controller?.abort(), 15000);
  try {
    const headers = new globalThis.Headers({
      Accept: "application/json",
      Authorization: `Bearer ${token.value.trim()}`,
    });
    if (props.endpoint.payloadKind === "json")
      headers.set("Content-Type", "application/json");
    if (props.endpoint.payloadKind === "text")
      headers.set("Content-Type", "text/plain; charset=utf-8");
    if (
      props.endpoint.payloadKind === "form" &&
      props.endpoint.id !== "simple-get"
    )
      headers.set("Content-Type", "application/x-www-form-urlencoded");
    if (supportsIdempotency.value && idempotencyKey.value.trim())
      headers.set("Idempotency-Key", idempotencyKey.value.trim());

    const response = await globalThis.fetch(requestURL.value, {
      method: props.endpoint.method,
      headers,
      signal: controller.signal,
      ...(props.endpoint.method !== "GET" &&
      props.endpoint.payloadKind !== "none"
        ? { body: payload.value }
        : {}),
    });
    const responseHeaders = [
      ["content-type", response.headers.get("Content-Type")],
      ["x-request-id", response.headers.get("X-Request-ID")],
      ["retry-after", response.headers.get("Retry-After")],
    ]
      .filter((item): item is [string, string] => Boolean(item[1]))
      .map(([key, value]) => `${key}: ${value}`)
      .join("\n");
    result.value = {
      status: response.status,
      statusText: response.statusText,
      elapsed: Math.round(globalThis.performance.now() - started),
      headers: responseHeaders || "(无可展示的响应头)",
      body: prettyBody(await response.text()),
    };
  } catch {
    const aborted = controller.signal.aborted;
    error.value = aborted
      ? "请求已取消或等待超过 15 秒"
      : "无法连接到 NotifyRelay";
  } finally {
    if (timer !== undefined) globalThis.clearTimeout(timer);
    timer = undefined;
    controller = undefined;
    busy.value = false;
  }
}

async function copy(kind: "request" | "response") {
  await globalThis.navigator.clipboard.writeText(
    kind === "request" ? requestPreview.value : responsePreview.value,
  );
  copied.value = kind;
  globalThis.setTimeout(() => {
    if (copied.value === kind) copied.value = "";
  }, 1800);
}

function close() {
  controller?.abort();
  visible.value = false;
}

watch(token, persistToken, { flush: "sync" });
watch(
  [
    payload,
    messageID,
    idempotencyKey,
    alsoApplyRoutes,
    title,
    routeKey,
    level,
    source,
    contentFormat,
  ],
  persistParams,
  {
    flush: "sync",
  },
);

onBeforeUnmount(() => {
  controller?.abort();
  if (timer !== undefined) globalThis.clearTimeout(timer);
});
</script>

<template>
  <el-dialog
    v-model="visible"
    class="api-call-dialog"
    width="1120px"
    align-center
    destroy-on-close
    :show-close="false"
    :close-on-click-modal="false"
    @closed="emit('close')"
  >
    <template #header>
      <header class="dialog-heading api-call-heading">
        <div>
          <p class="eyebrow">API 调试</p>
          <div class="endpoint-title-line">
            <span :class="['http-method', endpoint.method.toLowerCase()]">{{
              endpoint.method
            }}</span>
            <h2>{{ endpoint.name }}</h2>
          </div>
          <code>{{ endpoint.path }}</code>
        </div>
        <div class="api-call-heading-actions">
          <button
            type="button"
            class="icon-button"
            title="恢复当前 API 的默认参数"
            aria-label="恢复当前 API 的默认参数"
            :disabled="busy"
            @click="resetParams"
          >
            <RotateCcw />
          </button>
          <button
            type="button"
            class="icon-button"
            title="关闭"
            aria-label="关闭"
            @click="close"
          >
            <X />
          </button>
        </div>
      </header>
    </template>

    <div class="api-call-panel">
      <div class="api-call-controls">
        <label class="api-token-field">
          <span>API Token</span>
          <span class="api-secret-control">
            <input
              v-model="token"
              :type="showToken ? 'text' : 'password'"
              autocomplete="off"
              placeholder="粘贴完整 API Token"
            />
            <button
              type="button"
              class="icon-button"
              :title="showToken ? '隐藏 Token' : '显示 Token'"
              :aria-label="showToken ? '隐藏 Token' : '显示 Token'"
              @click="showToken = !showToken"
            >
              <EyeOff v-if="showToken" /><Eye v-else />
            </button>
            <button
              type="button"
              class="icon-button"
              title="清除已暂存的 Token"
              aria-label="清除已暂存的 Token"
              :disabled="!token"
              @click="clearToken"
            >
              <Trash2 />
            </button>
          </span>
          <small>保存在当前标签页会话中；请求预览始终脱敏。</small>
        </label>

        <label v-if="endpoint.id === 'status'">
          <span>消息 ID</span>
          <input v-model="messageID" placeholder="例如：01JZ..." />
        </label>
        <label v-if="supportsIdempotency">
          <span>Idempotency-Key</span>
          <input v-model="idempotencyKey" placeholder="可选" />
        </label>
        <label v-if="supportsPlainTextParams">
          <span>标题 (title)</span>
          <input v-model="title" placeholder="可选，如：部署完成" />
        </label>
        <label v-if="supportsPlainTextParams">
          <span>路由键 (route_key)</span>
          <input v-model="routeKey" placeholder="可选，留空使用令牌默认" />
        </label>
        <label v-if="supportsPlainTextParams">
          <span>级别 (level)</span>
          <select v-model="level">
            <option value="">默认 (info)</option>
            <option value="debug">debug</option>
            <option value="info">info</option>
            <option value="success">success</option>
            <option value="warning">warning</option>
            <option value="error">error</option>
            <option value="critical">critical</option>
          </select>
        </label>
        <label v-if="supportsPlainTextParams">
          <span>来源 (source)</span>
          <input v-model="source" placeholder="可选，如：deploy" />
        </label>
        <label v-if="supportsPlainTextParams">
          <span>正文格式 (content_format)</span>
          <select v-model="contentFormat">
            <option value="">默认 (text)</option>
            <option value="text">text</option>
            <option value="markdown">markdown</option>
          </select>
        </label>
        <label v-if="supportsRoutes" class="check-row api-call-check">
          <input v-model="alsoApplyRoutes" type="checkbox" />同时应用路由
        </label>
      </div>

      <label v-if="endpoint.payloadKind !== 'none'" class="api-payload-editor">
        <span>{{ payloadLabel }}</span>
        <textarea v-model="payload" spellcheck="false"></textarea>
      </label>

      <p v-if="error" class="form-error api-call-error" role="alert">
        {{ error }}
      </p>

      <div class="api-call-actions">
        <small v-if="endpoint.id !== 'status'"
          >调用会创建真实消息并可能触发通知投递。</small
        >
        <button
          type="button"
          class="primary api-send-button"
          :disabled="busy"
          @click="send"
        >
          <span class="api-send-icon" aria-hidden="true"><Play /></span>
          <span>{{ busy ? "调用中..." : "发送请求" }}</span>
        </button>
      </div>

      <div class="api-console-grid">
        <section class="api-console-pane">
          <div class="api-section-heading">
            <h3>请求内容</h3>
            <button
              type="button"
              class="icon-button code-copy"
              :title="copied === 'request' ? '已复制' : '复制请求'"
              :aria-label="copied === 'request' ? '已复制请求' : '复制请求内容'"
              @click="copy('request')"
            >
              <Check v-if="copied === 'request'" /><Copy v-else />
            </button>
          </div>
          <pre class="api-code"><code>{{ requestPreview }}</code></pre>
        </section>

        <section class="api-console-pane" aria-live="polite">
          <div class="api-section-heading">
            <div class="api-response-heading">
              <h3>响应内容</h3>
              <span
                v-if="result"
                :class="[
                  'api-response-status',
                  { success: result.status < 400 },
                ]"
              >
                {{ result.status }} · {{ result.elapsed }} ms
              </span>
            </div>
            <button
              type="button"
              class="icon-button code-copy"
              :title="copied === 'response' ? '已复制' : '复制响应'"
              :aria-label="
                copied === 'response' ? '已复制响应' : '复制响应内容'
              "
              :disabled="!result"
              @click="copy('response')"
            >
              <Check v-if="copied === 'response'" /><Copy v-else />
            </button>
          </div>
          <pre
            class="api-code"
            :class="{ 'is-empty': !result }"
          ><code>{{ responsePreview }}</code></pre>
        </section>
      </div>
    </div>
  </el-dialog>
</template>
