<script setup lang="ts">
import { computed, ref } from "vue";
import { Check, Copy, ExternalLink, SquareTerminal } from "lucide-vue-next";
import ApiCallDialog, { type APICallEndpoint } from "./ApiCallDialog.vue";

type EndpointID =
  "simple-post" | "simple-get" | "single" | "single-text" | "batch" | "status";
type GuideEndpoint = APICallEndpoint & {
  scope: string;
  description: string;
  curl: string;
  response: string;
};

const baseURL =
  globalThis.location?.origin ?? "https://notifyrelay.example.com";
const selectedID = ref<EndpointID>("simple-post");
const copied = ref("");
const callEndpoint = ref<APICallEndpoint | null>(null);
const endpoints: GuideEndpoint[] = [
  {
    id: "simple-post" as const,
    method: "POST",
    path: "/api/v1/push",
    name: "简化推送",
    scope: "messages:send",
    description: "使用 URL 编码表单提交标题、正文和路由键，持久化后返回 202。",
    payloadKind: "form" as const,
    defaultPayload:
      "title=部署完成&content=api-v1+已成功发布。&route_key=operations",
    curl: `curl --request POST '${baseURL}/api/v1/push' \\
  --data-urlencode "token=\${NOTIFYRELAY_TOKEN}" \\
  --data-urlencode 'title=部署完成' \\
  --data-urlencode 'content=api-v1 已成功发布。' \\
  --data-urlencode 'route_key=operations'`,
    response: `{
  "data": {
    "message_id": "01JZ...",
    "status": "routed",
    "delivery_count": 2,
    "digest_target_count": 0,
    "deduplicated": false
  },
  "request_id": "01JZ..."
}`,
  },
  {
    id: "simple-get" as const,
    method: "GET",
    path: "/api/v1/push",
    name: "简化推送（GET）",
    scope: "messages:send",
    description:
      "通过 query 参数提交简化消息，适用于只能发起 GET 请求的调用方。",
    payloadKind: "form" as const,
    defaultPayload:
      "title=节点恢复&content=worker-03+已恢复健康检查&route_key=infrastructure",
    curl: `curl --get '${baseURL}/api/v1/push' \\
  --data-urlencode "token=\${NOTIFYRELAY_TOKEN}" \\
  --data-urlencode 'title=节点恢复' \\
  --data-urlencode 'content=worker-03 已恢复健康检查' \\
  --data-urlencode 'route_key=infrastructure'`,
    response: `{
  "data": {
    "message_id": "01JZ...",
    "status": "routed",
    "delivery_count": 1,
    "digest_target_count": 0,
    "deduplicated": false
  },
  "request_id": "01JZ..."
}`,
  },
  {
    id: "single" as const,
    method: "POST",
    path: "/api/v1/messages",
    name: "发送单条消息",
    scope: "messages:send",
    description: "接收一条消息，完成持久化和路由计算后返回 202。",
    payloadKind: "json" as const,
    defaultPayload: `{
  "title": "部署完成",
  "content": "**api-v1** 已成功发布。",
  "content_format": "markdown",
  "level": "success",
  "source": "deploy",
  "route_key": "operations",
  "tags": ["production", "deploy"],
  "metadata": {"version": "v1.4.0"}
}`,
    curl: `curl --request POST '${baseURL}/api/v1/messages' \\
  --header "Authorization: Bearer \${NOTIFYRELAY_TOKEN}" \\
  --header 'Content-Type: application/json' \\
  --header 'Idempotency-Key: deploy-production-v1.4.0' \\
  --data '{
    "title": "部署完成",
    "content": "**api-v1** 已成功发布。",
    "content_format": "markdown",
    "level": "success",
    "source": "deploy",
    "route_key": "operations",
    "tags": ["production", "deploy"],
    "metadata": {"version": "v1.4.0"}
  }'`,
    response: `{
  "data": {
    "message_id": "01JZ...",
    "status": "routed",
    "delivery_count": 2,
    "digest_target_count": 0,
    "deduplicated": false
  },
  "request_id": "01JZ..."
}`,
  },
  {
    id: "single-text" as const,
    method: "POST",
    path: "/api/v1/messages",
    name: "发送纯文本消息",
    scope: "messages:send",
    description:
      "使用 Content-Type: text/plain 直接以请求体作为消息正文，无需 JSON 转义；标题、路由键等参数通过 URL 查询参数（或 X-* 请求头）传递。",
    payloadKind: "text" as const,
    defaultPayload: "api-v1 已成功发布。\n集群健康检查全部通过。",
    curl: `curl --request POST '${baseURL}/api/v1/messages?title=%E9%83%A8%E7%BD%B2%E5%AE%8C%E6%88%90&route_key=operations&level=success&source=deploy&content_format=text' \\
  --header "Authorization: Bearer \${NOTIFYRELAY_TOKEN}" \\
  --header 'Content-Type: text/plain; charset=utf-8' \\
  --header 'Idempotency-Key: deploy-production-v1.4.0' \\
  --data-binary $'api-v1 已成功发布。\\n集群健康检查全部通过。'`,
    response: `{
  "data": {
    "message_id": "01JZ...",
    "status": "routed",
    "delivery_count": 2,
    "digest_target_count": 0,
    "deduplicated": false
  },
  "request_id": "01JZ..."
}`,
  },
  {
    id: "batch" as const,
    method: "POST",
    path: "/api/v1/messages/batch",
    name: "批量发送消息",
    scope: "messages:send",
    description: "在一个原子事务中提交 1 到 500 条消息，任一条失败则全部回滚。",
    payloadKind: "json" as const,
    defaultPayload: `{
  "atomic": true,
  "messages": [
    {
      "title": "节点离线",
      "content": "worker-03 未响应健康检查",
      "level": "error",
      "source": "monitor",
      "route_key": "infrastructure"
    }
  ]
}`,
    curl: `curl --request POST '${baseURL}/api/v1/messages/batch' \\
  --header "Authorization: Bearer \${NOTIFYRELAY_TOKEN}" \\
  --header 'Content-Type: application/json' \\
  --data '{
    "atomic": true,
    "messages": [
      {
        "title": "节点离线",
        "content": "worker-03 未响应健康检查",
        "level": "error",
        "source": "monitor",
        "route_key": "infrastructure",
        "idempotency_key": "health-worker-03-1700000000"
      },
      {
        "title": "队列积压",
        "content": "待处理任务超过 1000",
        "level": "warning",
        "source": "monitor",
        "route_key": "infrastructure",
        "idempotency_key": "queue-depth-1700000000"
      }
    ]
  }'`,
    response: `{
  "data": {
    "items": [
      {"message_id": "01JZ...", "status": "routed", "delivery_count": 1, "digest_target_count": 0, "deduplicated": false},
      {"message_id": "01JZ...", "status": "routed", "delivery_count": 1, "digest_target_count": 0, "deduplicated": false}
    ]
  },
  "request_id": "01JZ..."
}`,
  },
  {
    id: "status" as const,
    method: "GET",
    path: "/api/v1/messages/{id}",
    name: "查询消息状态",
    scope: "messages:read:self",
    description: "查询当前令牌创建的消息。其他令牌创建的消息不会被暴露。",
    payloadKind: "none" as const,
    defaultPayload: "",
    curl: `curl --request GET "${baseURL}/api/v1/messages/\${MESSAGE_ID}" \\
  --header "Authorization: Bearer \${NOTIFYRELAY_TOKEN}"`,
    response: `{
  "data": {
    "message_id": "01JZ...",
    "status": "completed",
    "delivery_count": 2,
    "digest_target_count": 0,
    "created_at": "2026-08-02T10:30:00Z",
    "updated_at": "2026-08-02T10:30:03Z"
  },
  "request_id": "01JZ..."
}`,
  },
];
const selected = computed(
  () => endpoints.find((item) => item.id === selectedID.value) ?? endpoints[0],
);

const messageFields = [
  ["title", "string", "可选，最多 256 个字符"],
  ["content", "string", "正文，最大 64 KiB"],
  ["content_format", "text | markdown", "默认 text"],
  ["level", "debug | info | success | warning | error | critical", "默认 info"],
  ["source", "string", "可选，标识消息来源"],
  ["route_key", "string", "可选，留空时使用令牌默认路由键"],
  ["tags", "string[]", "可选，最多 32 个标签"],
  ["metadata", "object", "可选，最大 32 KiB、最多 8 层"],
  ["scheduled_at", "RFC 3339", "可选，最多提前 30 天"],
  ["expires_at", "RFC 3339", "可选，必须晚于计划发送时间"],
  ["channel_ids", "string[]", "可选，需要直接投递权限及通道允许列表"],
];
const simpleMessageFields = [
  ["token", "string", "参数或 Bearer 请求头至少提供一种"],
  ["title", "string", "可选，最多 256 个字符"],
  ["content", "string", "必填且不能为空，最大 64 KiB"],
  ["route_key", "string", "可选，留空时使用令牌默认路由键"],
];
const plainTextMessageFields = [
  ["Body", "text/plain", "必填且不能为空，原始请求体即消息正文，最大 64 KiB"],
  [
    "title / X-Title",
    "query / header",
    "可选，最多 256 个字符（中文推荐使用 URL 参数）",
  ],
  [
    "route_key / X-Route-Key",
    "query / header",
    "可选，留空时使用令牌默认路由键",
  ],
  [
    "level / X-Level",
    "query / header",
    "debug | info | success | warning | error | critical，默认 info",
  ],
  ["source / X-Source", "query / header", "可选，标识消息来源"],
  [
    "content_format / X-Content-Format",
    "query / header",
    "text | markdown，默认 text",
  ],
];

async function copyCode(key: string, value: string) {
  await globalThis.navigator.clipboard.writeText(value);
  copied.value = key;
  globalThis.setTimeout(() => {
    if (copied.value === key) copied.value = "";
  }, 1800);
}
</script>

<template>
  <div class="api-guide">
    <section class="api-intro-band">
      <div>
        <span class="api-intro-icon"><ExternalLink /></span>
        <div>
          <strong>API Token 认证</strong>
          <p>
            公开接口支持
            <code>Authorization: Bearer &lt;token&gt;</code>；简化推送也可使用
            <code>token</code> 参数。基础地址为 <code>{{ baseURL }}</code
            >。
          </p>
        </div>
      </div>
      <small>提交接口返回 202 仅表示消息已持久化，不代表通知已送达。</small>
    </section>

    <div class="api-guide-layout">
      <nav class="endpoint-list" aria-label="API 端点">
        <p class="endpoint-list-title">消息 API</p>
        <button
          v-for="endpoint in endpoints"
          :key="endpoint.id"
          type="button"
          :class="{ active: endpoint.id === selectedID }"
          @click="selectedID = endpoint.id"
        >
          <span :class="['http-method', endpoint.method.toLowerCase()]">
            {{ endpoint.method }}
          </span>
          <span>
            <strong>{{ endpoint.name }}</strong>
            <code>{{ endpoint.path }}</code>
          </span>
        </button>
      </nav>

      <article class="endpoint-detail">
        <header>
          <div class="endpoint-title-line">
            <span :class="['http-method', selected.method.toLowerCase()]">
              {{ selected.method }}
            </span>
            <h2>{{ selected.name }}</h2>
            <button
              type="button"
              class="secondary endpoint-call-button"
              @click="callEndpoint = selected"
            >
              <span class="endpoint-call-icon" aria-hidden="true"
                ><SquareTerminal
              /></span>
              <span>发起调用</span>
            </button>
          </div>
          <code class="endpoint-path">{{ selected.path }}</code>
          <p>{{ selected.description }}</p>
          <span class="required-scope"
            >需要权限：<code>{{ selected.scope }}</code></span
          >
        </header>

        <section class="api-doc-section">
          <div class="api-section-heading">
            <h3>cURL 请求</h3>
            <button
              type="button"
              class="icon-button code-copy"
              :aria-label="
                copied === `${selected.id}-curl` ? '已复制请求' : '复制请求'
              "
              :title="copied === `${selected.id}-curl` ? '已复制' : '复制请求'"
              @click="copyCode(`${selected.id}-curl`, selected.curl)"
            >
              <Check v-if="copied === `${selected.id}-curl`" /><Copy v-else />
            </button>
          </div>
          <pre class="api-code"><code>{{ selected.curl }}</code></pre>
        </section>

        <section class="api-doc-section">
          <div class="api-section-heading">
            <h3>{{ selected.id === "status" ? "查询响应" : "已接收响应" }}</h3>
            <button
              type="button"
              class="icon-button code-copy"
              :aria-label="
                copied === `${selected.id}-response` ? '已复制响应' : '复制响应'
              "
              :title="
                copied === `${selected.id}-response` ? '已复制' : '复制响应'
              "
              @click="copyCode(`${selected.id}-response`, selected.response)"
            >
              <Check v-if="copied === `${selected.id}-response`" /><Copy
                v-else
              />
            </button>
          </div>
          <pre class="api-code"><code>{{ selected.response }}</code></pre>
        </section>

        <section v-if="selected.id !== 'status'" class="api-doc-section">
          <aside class="direct-send-note">
            <strong>异步接收</strong>
            <p>
              <code>202 Accepted</code>
              只表示消息已经持久化并进入处理流程，不表示外部通道已经发送成功。
            </p>
          </aside>
          <h3>消息字段</h3>
          <div class="api-field-table">
            <div
              v-for="field in selected.id.startsWith('simple')
                ? simpleMessageFields
                : selected.id === 'single-text'
                  ? plainTextMessageFields
                  : messageFields"
              :key="field[0]"
            >
              <code>{{ field[0] }}</code
              ><span>{{ field[1] }}</span
              ><span>{{ field[2] }}</span>
            </div>
          </div>
          <aside
            v-if="selected.id === 'single' || selected.id === 'batch'"
            class="direct-send-note"
          >
            <strong>直接投递</strong>
            <p>
              请求中传入 <code>channel_ids</code> 需要
              <code>messages:send:direct</code>
              权限，且通道必须在令牌允许列表中。 添加
              <code>?also_apply_routes=true</code> 可同时应用路由，但还需要
              <code>messages:send:routes-and-direct</code> 权限。
            </p>
          </aside>
          <aside v-if="selected.id === 'simple-get'" class="direct-send-note">
            <strong>GET 调用注意</strong>
            <p>
              Token 和消息内容会进入 URL、浏览器历史及部分代理日志，URL
              长度也受部署环境限制。自动化调用优先使用
              POST；简化接口不提供幂等键，重试可能创建重复消息。
            </p>
          </aside>
        </section>

        <section class="api-doc-section">
          <h3>常见错误</h3>
          <div class="api-error-table">
            <div><code>400</code><span>请求 JSON 或查询参数不合法</span></div>
            <div>
              <code>401</code><span>令牌无效、已停用、已撤销或已过期</span>
            </div>
            <div>
              <code>403</code><span>令牌缺少所需权限或通道不在允许列表</span>
            </div>
            <div>
              <code>409</code
              ><span>幂等键冲突、摘要窗口已关闭或直接指定的通道已停用</span>
            </div>
            <div><code>422</code><span>字段校验失败或没有匹配路由</span></div>
            <div>
              <code>429 / 503</code><span>按 Retry-After 响应头等待后重试</span>
            </div>
          </div>
        </section>
      </article>
    </div>
    <ApiCallDialog
      v-if="callEndpoint"
      :endpoint="callEndpoint"
      @close="callEndpoint = null"
    />
  </div>
</template>
