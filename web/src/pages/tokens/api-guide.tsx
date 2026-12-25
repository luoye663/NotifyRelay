import * as React from "react";
import {
  Check,
  Copy,
  ExternalLink,
  Eye,
  EyeOff,
  Loader2,
  Play,
  RotateCcw,
  SquareTerminal,
  Trash2,
} from "lucide-react";
import { toast } from "sonner";
import type { Channel } from "@/api/channels";
import type { APIToken } from "@/api/tokens-deliveries-digests";
import { DirectChannelPicker } from "./direct-channel-picker";
import { cn } from "@/lib/utils";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { NativeSelect } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { ErrorAlert } from "@/components/shared/page-header";

export type EndpointID =
  "simple-post" | "simple-get" | "single" | "single-text" | "batch" | "status";

export interface GuideEndpoint {
  id: EndpointID;
  method: "GET" | "POST";
  path: string;
  name: string;
  scope: string;
  description: string;
  payloadKind: "form" | "json" | "text" | "none";
  defaultPayload: string;
  curl: string;
  response: string;
}

const MESSAGE_FIELDS = [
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
  [
    "channel_ids",
    "string[]",
    "可选，填写允许直发的通道短 ID 或系统 ID，不能填通道名称",
  ],
  [
    "also_apply_routes",
    "boolean",
    "指定通道时可设为 true，同时匹配路由，默认 false",
  ],
];

const SIMPLE_FIELDS = [
  ["token", "string", "参数或 Bearer 请求头至少提供一种"],
  ["title", "string", "可选，最多 256 个字符"],
  ["content", "string", "必填且不能为空，最大 64 KiB"],
  ["route_key", "string", "可选，留空时使用令牌默认路由键"],
];

const PLAIN_TEXT_FIELDS = [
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

const ERROR_CODES = [
  ["400", "请求 JSON 或查询参数不合法"],
  ["401", "令牌无效、已停用、已撤销或已过期"],
  ["403", "令牌缺少权限、通道 ID 无效或未获授权"],
  ["409", "幂等键冲突、摘要窗口已关闭或直发通道已停用或归档"],
  ["422", "字段校验失败、没有匹配路由或缺少可用模板"],
  ["429 / 503", "按 Retry-After 响应头等待后重试"],
];

function buildEndpoints(baseURL: string): GuideEndpoint[] {
  return [
    {
      id: "simple-post",
      method: "POST",
      path: "/api/v1/push",
      name: "简化推送",
      scope: "messages:send",
      description:
        "使用 URL 编码表单提交标题、正文和路由键，持久化后返回 202。",
      payloadKind: "form",
      defaultPayload:
        "title=部署完成&content=api-v1+已成功发布。&route_key=operations",
      curl: `curl --request POST '${baseURL}/api/v1/push' \\\n  --data-urlencode "token=\${NOTIFYRELAY_TOKEN}" \\\n  --data-urlencode 'title=部署完成' \\\n  --data-urlencode 'content=api-v1 已成功发布。' \\\n  --data-urlencode 'route_key=operations'`,
      response: `{\n  "data": {\n    "message_id": "01JZ...",\n    "status": "routed",\n    "delivery_count": 2,\n    "digest_target_count": 0,\n    "deduplicated": false\n  },\n  "request_id": "01JZ..."\n}`,
    },
    {
      id: "simple-get",
      method: "GET",
      path: "/api/v1/push",
      name: "简化推送（GET）",
      scope: "messages:send",
      description:
        "通过 query 参数提交简化消息，适用于只能发起 GET 请求的调用方。",
      payloadKind: "form",
      defaultPayload:
        "title=节点恢复&content=worker-03+已恢复健康检查&route_key=infrastructure",
      curl: `curl --get '${baseURL}/api/v1/push' \\\n  --data-urlencode "token=\${NOTIFYRELAY_TOKEN}" \\\n  --data-urlencode 'title=节点恢复' \\\n  --data-urlencode 'content=worker-03 已恢复健康检查' \\\n  --data-urlencode 'route_key=infrastructure'`,
      response: `{\n  "data": {\n    "message_id": "01JZ...",\n    "status": "routed",\n    "delivery_count": 1,\n    "digest_target_count": 0,\n    "deduplicated": false\n  },\n  "request_id": "01JZ..."\n}`,
    },
    {
      id: "single",
      method: "POST",
      path: "/api/v1/messages",
      name: "发送单条消息",
      scope: "messages:send",
      description: "接收一条消息，完成持久化和路由计算后返回 202。",
      payloadKind: "json",
      defaultPayload: `{\n  "title": "部署完成",\n  "content": "**api-v1** 已成功发布。",\n  "content_format": "markdown",\n  "level": "success",\n  "source": "deploy",\n  "route_key": "operations",\n  "tags": ["production", "deploy"],\n  "metadata": {"version": "v1.4.0"}\n}`,
      curl: `curl --request POST '${baseURL}/api/v1/messages' \\\n  --header "Authorization: Bearer \${NOTIFYRELAY_TOKEN}" \\\n  --header 'Content-Type: application/json' \\\n  --header 'Idempotency-Key: deploy-production-v1.4.0' \\\n  --data '{\n    "title": "部署完成",\n    "content": "**api-v1** 已成功发布。",\n    "content_format": "markdown",\n    "level": "success",\n    "source": "deploy",\n    "route_key": "operations",\n    "tags": ["production", "deploy"],\n    "metadata": {"version": "v1.4.0"}\n  }'`,
      response: `{\n  "data": {\n    "message_id": "01JZ...",\n    "status": "routed",\n    "delivery_count": 2,\n    "digest_target_count": 0,\n    "deduplicated": false\n  },\n  "request_id": "01JZ..."\n}`,
    },
    {
      id: "single-text",
      method: "POST",
      path: "/api/v1/messages",
      name: "发送纯文本消息",
      scope: "messages:send",
      description:
        "使用 Content-Type: text/plain 直接以请求体作为消息正文，无需 JSON 转义；标题、路由键等参数通过 URL 查询参数（或 X-* 请求头）传递。",
      payloadKind: "text",
      defaultPayload: "api-v1 已成功发布。\n集群健康检查全部通过。",
      curl: `curl --request POST '${baseURL}/api/v1/messages?title=%E9%83%A8%E7%BD%B2%E5%AE%8C%E6%88%90&route_key=operations&level=success&source=deploy&content_format=text' \\\n  --header "Authorization: Bearer \${NOTIFYRELAY_TOKEN}" \\\n  --header 'Content-Type: text/plain; charset=utf-8' \\\n  --header 'Idempotency-Key: deploy-production-v1.4.0' \\\n  --data-binary $'api-v1 已成功发布。\\n集群健康检查全部通过。'`,
      response: `{\n  "data": {\n    "message_id": "01JZ...",\n    "status": "routed",\n    "delivery_count": 2,\n    "digest_target_count": 0,\n    "deduplicated": false\n  },\n  "request_id": "01JZ..."\n}`,
    },
    {
      id: "batch",
      method: "POST",
      path: "/api/v1/messages/batch",
      name: "批量发送消息",
      scope: "messages:send",
      description:
        "在一个原子事务中提交 1 到 500 条消息，任一条失败则全部回滚。",
      payloadKind: "json",
      defaultPayload: `{\n  "atomic": true,\n  "messages": [\n    {\n      "title": "节点离线",\n      "content": "worker-03 未响应健康检查",\n      "level": "error",\n      "source": "monitor",\n      "route_key": "infrastructure"\n    }\n  ]\n}`,
      curl: `curl --request POST '${baseURL}/api/v1/messages/batch' \\\n  --header "Authorization: Bearer \${NOTIFYRELAY_TOKEN}" \\\n  --header 'Content-Type: application/json' \\\n  --data '{\n    "atomic": true,\n    "messages": [\n      {\n        "title": "节点离线",\n        "content": "worker-03 未响应健康检查",\n        "level": "error",\n        "source": "monitor",\n        "route_key": "infrastructure"\n      }\n    ]\n  }'`,
      response: `{\n  "data": {\n    "items": [\n      {"message_id": "01JZ...", "status": "routed", "delivery_count": 1, "digest_target_count": 0, "deduplicated": false}\n    ]\n  },\n  "request_id": "01JZ..."\n}`,
    },
    {
      id: "status",
      method: "GET",
      path: "/api/v1/messages/{id}",
      name: "查询消息状态",
      scope: "messages:read:self",
      description: "查询当前令牌创建的消息。其他令牌创建的消息不会被暴露。",
      payloadKind: "none",
      defaultPayload: "",
      curl: `curl --request GET "${baseURL}/api/v1/messages/\${MESSAGE_ID}" \\\n  --header "Authorization: Bearer \${NOTIFYRELAY_TOKEN}"`,
      response: `{\n  "data": {\n    "message_id": "01JZ...",\n    "status": "completed",\n    "delivery_count": 2,\n    "digest_target_count": 0,\n    "created_at": "2026-08-02T10:30:00Z",\n    "updated_at": "2026-08-02T10:30:03Z"\n  },\n  "request_id": "01JZ..."\n}`,
    },
  ];
}

function MethodBadge({ method }: { method: "GET" | "POST" }) {
  return (
    <Badge
      variant={method === "GET" ? "info" : "success"}
      className="w-12 justify-center font-mono text-[10px] font-semibold"
    >
      {method}
    </Badge>
  );
}

const TOKEN_STORAGE_KEY = "notifyrelay_api_debug_token";

interface GuideProps {
  channels: Channel[];
  tokens: APIToken[];
}

function ApiCallDialog({
  channels,
  tokens,
  endpoint,
  onClose,
}: GuideProps & {
  endpoint: GuideEndpoint;
  onClose: () => void;
}) {
  const paramsKey = `notifyrelay_api_debug_params:${endpoint.id}`;
  const [token, setToken] = React.useState(() => {
    try {
      return window.sessionStorage?.getItem(TOKEN_STORAGE_KEY) ?? "";
    } catch {
      return "";
    }
  });
  const [showToken, setShowToken] = React.useState(false);

  const initial = React.useMemo(() => {
    const defaults = {
      payload: endpoint.defaultPayload,
      messageID: "",
      idempotencyKey: "",
      title: "",
      routeKey: "",
      level: "",
      source: "",
      contentFormat: "",
    };
    try {
      const raw = window.sessionStorage?.getItem(paramsKey);
      if (!raw) return defaults;
      const parsed = JSON.parse(raw) as Partial<typeof defaults>;
      return { ...defaults, ...parsed };
    } catch {
      return defaults;
    }
  }, [endpoint.defaultPayload, paramsKey]);

  const [payload, setPayload] = React.useState(initial.payload);
  const [messageID, setMessageID] = React.useState(initial.messageID);
  const [idempotencyKey, setIdempotencyKey] = React.useState(
    initial.idempotencyKey,
  );
  const [title, setTitle] = React.useState(initial.title);
  const [routeKey, setRouteKey] = React.useState(initial.routeKey);
  const [level, setLevel] = React.useState(initial.level);
  const [source, setSource] = React.useState(initial.source);
  const [contentFormat, setContentFormat] = React.useState(
    initial.contentFormat,
  );
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
  const [result, setResult] = React.useState<{
    status: number;
    statusText: string;
    elapsed: number;
    headers: string;
    body: string;
  } | null>(null);
  const [copied, setCopied] = React.useState<"request" | "response" | "">("");

  const controllerRef = React.useRef<AbortController | undefined>(undefined);

  const supportsRoutes = endpoint.id === "single" || endpoint.id === "batch";
  const supportsIdempotency =
    endpoint.id === "single" || endpoint.id === "single-text";
  const supportsPlainText = endpoint.payloadKind === "text";

  React.useEffect(() => {
    try {
      if (token) window.sessionStorage?.setItem(TOKEN_STORAGE_KEY, token);
      else window.sessionStorage?.removeItem(TOKEN_STORAGE_KEY);
    } catch {
      // ignore
    }
  }, [token]);

  React.useEffect(() => {
    try {
      window.sessionStorage?.setItem(
        paramsKey,
        JSON.stringify({
          payload,
          messageID,
          idempotencyKey,
          title,
          routeKey,
          level,
          source,
          contentFormat,
        }),
      );
    } catch {
      // ignore
    }
  }, [
    paramsKey,
    payload,
    messageID,
    idempotencyKey,
    title,
    routeKey,
    level,
    source,
    contentFormat,
  ]);

  React.useEffect(() => {
    return () => controllerRef.current?.abort();
  }, []);

  const resolvedPath =
    endpoint.id === "status"
      ? endpoint.path.replace(
          "{id}",
          encodeURIComponent(messageID.trim() || "{id}"),
        )
      : endpoint.path;

  const requestURL = React.useMemo(() => {
    const query = new URLSearchParams();
    if (endpoint.id === "simple-get") {
      new URLSearchParams(payload).forEach((v, k) => query.append(k, v));
    }
    if (supportsPlainText) {
      if (title) query.set("title", title);
      if (routeKey.trim()) query.set("route_key", routeKey.trim());
      if (level) query.set("level", level);
      if (source.trim()) query.set("source", source.trim());
      if (contentFormat) query.set("content_format", contentFormat);
    }
    return `${resolvedPath}${query.size ? `?${query}` : ""}`;
  }, [
    endpoint.id,
    payload,
    supportsPlainText,
    title,
    routeKey,
    level,
    source,
    contentFormat,
    resolvedPath,
  ]);

  const requestPreview = React.useMemo(() => {
    const headers = [
      "Accept: application/json",
      "Authorization: Bearer ••••••••",
    ];
    if (endpoint.payloadKind === "json")
      headers.push("Content-Type: application/json");
    if (endpoint.payloadKind === "text")
      headers.push("Content-Type: text/plain; charset=utf-8");
    if (endpoint.payloadKind === "form" && endpoint.id !== "simple-get")
      headers.push("Content-Type: application/x-www-form-urlencoded");
    if (supportsIdempotency && idempotencyKey.trim())
      headers.push(`Idempotency-Key: ${idempotencyKey.trim()}`);
    const lines = [`${endpoint.method} ${requestURL} HTTP/1.1`, ...headers];
    if (endpoint.method !== "GET" && endpoint.payloadKind !== "none") {
      lines.push("", payload);
    }
    return lines.join("\n");
  }, [
    endpoint.id,
    endpoint.method,
    endpoint.payloadKind,
    idempotencyKey,
    payload,
    requestURL,
    supportsIdempotency,
  ]);

  const responsePreview = result
    ? [
        `HTTP ${result.status} ${result.statusText}`.trim(),
        result.headers,
        "",
        result.body,
      ].join("\n")
    : "尚未发起请求";

  const validate = () => {
    if (!token.trim()) return "请输入 API Token";
    if (endpoint.id === "status" && !messageID.trim()) return "请输入消息 ID";
    if (endpoint.payloadKind === "json") {
      try {
        const val = JSON.parse(payload);
        if (!val || Array.isArray(val) || typeof val !== "object")
          return "JSON 正文必须是对象";
      } catch {
        return "JSON 正文格式不正确";
      }
    }
    if (endpoint.payloadKind === "form") {
      const values = new URLSearchParams(payload);
      if (!values.get("content")) return "表单参数 content 不能为空";
      if (
        [...values.keys()].some(
          (k) => !["title", "content", "route_key"].includes(k),
        )
      ) {
        return "表单只支持 title、content 和 route_key";
      }
    }
    if (endpoint.payloadKind === "text" && !payload)
      return "纯文本正文不能为空";
    return "";
  };

  const send = async () => {
    const err = validate();
    setError(err);
    if (err) return;
    setResult(null);
    setBusy(true);
    const controller = new AbortController();
    controllerRef.current = controller;
    const started = performance.now();
    const timer = window.setTimeout(() => controller.abort(), 15000);
    try {
      const headers = new Headers({
        Accept: "application/json",
        Authorization: `Bearer ${token.trim()}`,
      });
      if (endpoint.payloadKind === "json")
        headers.set("Content-Type", "application/json");
      if (endpoint.payloadKind === "text")
        headers.set("Content-Type", "text/plain; charset=utf-8");
      if (endpoint.payloadKind === "form" && endpoint.id !== "simple-get")
        headers.set("Content-Type", "application/x-www-form-urlencoded");
      if (supportsIdempotency && idempotencyKey.trim())
        headers.set("Idempotency-Key", idempotencyKey.trim());

      const response = await fetch(requestURL, {
        method: endpoint.method,
        headers,
        signal: controller.signal,
        ...(endpoint.method !== "GET" && endpoint.payloadKind !== "none"
          ? { body: payload }
          : {}),
      });
      const respHeaders = [
        ["content-type", response.headers.get("Content-Type")],
        ["x-request-id", response.headers.get("X-Request-ID")],
        ["retry-after", response.headers.get("Retry-After")],
      ]
        .filter((pair): pair is [string, string] => Boolean(pair[1]))
        .map(([k, v]) => `${k}: ${v}`)
        .join("\n");
      const rawBody = await response.text();
      let pretty = rawBody || "(空响应)";
      try {
        if (rawBody) pretty = JSON.stringify(JSON.parse(rawBody), null, 2);
      } catch {
        // keep raw
      }
      setResult({
        status: response.status,
        statusText: response.statusText,
        elapsed: Math.round(performance.now() - started),
        headers: respHeaders || "(无可展示的响应头)",
        body: pretty,
      });
    } catch {
      setError(
        controller.signal.aborted
          ? "请求已取消或等待超过 15 秒"
          : "无法连接到 NotifyRelay",
      );
    } finally {
      window.clearTimeout(timer);
      controllerRef.current = undefined;
      setBusy(false);
    }
  };

  const resetParams = () => {
    setPayload(endpoint.defaultPayload);
    setMessageID("");
    setIdempotencyKey("");
    setTitle("");
    setRouteKey("");
    setLevel("");
    setSource("");
    setContentFormat("");
    setError("");
    setResult(null);
    try {
      window.sessionStorage?.removeItem(paramsKey);
    } catch {
      // ignore
    }
  };

  const copyText = async (kind: "request" | "response") => {
    await navigator.clipboard.writeText(
      kind === "request" ? requestPreview : responsePreview,
    );
    setCopied(kind);
    toast.success(kind === "request" ? "请求内容已复制" : "响应内容已复制");
    window.setTimeout(() => setCopied((c) => (c === kind ? "" : c)), 1800);
  };

  const payloadLabel =
    endpoint.id === "simple-get"
      ? "查询参数"
      : endpoint.payloadKind === "form"
        ? "表单正文"
        : endpoint.payloadKind === "text"
          ? "纯文本正文"
          : "JSON 正文";

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) {
          controllerRef.current?.abort();
          onClose();
        }
      }}
    >
      <DialogContent className="max-w-5xl">
        <DialogHeader>
          <div className="flex flex-wrap items-center justify-between gap-2 pr-4">
            <div className="space-y-1">
              <p className="text-[11px] font-medium text-muted-foreground">
                接口调试
              </p>
              <div className="flex items-center gap-2">
                <MethodBadge method={endpoint.method} />
                <DialogTitle>{endpoint.name}</DialogTitle>
              </div>
              <code className="block text-xs text-muted-foreground">
                {endpoint.path}
              </code>
            </div>
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={busy}
              onClick={resetParams}
            >
              <RotateCcw className="size-3.5" />
              重置参数
            </Button>
          </div>
        </DialogHeader>

        <div className="mt-3 space-y-4">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div className="space-y-1.5 sm:col-span-2">
              <Label>API Token</Label>
              <div className="flex items-center gap-1.5">
                <Input
                  type={showToken ? "text" : "password"}
                  autoComplete="off"
                  placeholder="粘贴完整 API Token"
                  className="font-mono text-xs"
                  value={token}
                  onChange={(e) => setToken(e.target.value)}
                />
                <Button
                  type="button"
                  variant="outline"
                  size="icon"
                  aria-label={showToken ? "隐藏 Token" : "显示 Token"}
                  onClick={() => setShowToken((v) => !v)}
                >
                  {showToken ? <EyeOff /> : <Eye />}
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="icon"
                  aria-label="清除 Token"
                  disabled={!token}
                  onClick={() => {
                    setToken("");
                    setShowToken(false);
                  }}
                >
                  <Trash2 />
                </Button>
              </div>
              <p className="text-[11px] text-muted-foreground">
                令牌仅保存在当前标签页会话中，预览会隐藏令牌。
              </p>
            </div>

            {endpoint.id === "status" && (
              <div className="space-y-1.5">
                <Label>消息 ID</Label>
                <Input
                  className="font-mono text-xs"
                  placeholder="例如：01JZ..."
                  value={messageID}
                  onChange={(e) => setMessageID(e.target.value)}
                />
              </div>
            )}

            {supportsIdempotency && (
              <div className="space-y-1.5">
                <Label>Idempotency-Key</Label>
                <Input
                  className="font-mono text-xs"
                  placeholder="可选"
                  value={idempotencyKey}
                  onChange={(e) => setIdempotencyKey(e.target.value)}
                />
              </div>
            )}

            {supportsPlainText && (
              <>
                <div className="space-y-1.5">
                  <Label>标题 (title)</Label>
                  <Input
                    placeholder="可选，如：部署完成"
                    value={title}
                    onChange={(e) => setTitle(e.target.value)}
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>路由键 (route_key)</Label>
                  <Input
                    className="font-mono text-xs"
                    placeholder="可选，留空使用令牌默认"
                    value={routeKey}
                    onChange={(e) => setRouteKey(e.target.value)}
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>级别 (level)</Label>
                  <NativeSelect
                    value={level}
                    onChange={(e) => setLevel(e.target.value)}
                  >
                    <option value="">默认 (info)</option>
                    <option value="debug">debug</option>
                    <option value="info">info</option>
                    <option value="success">success</option>
                    <option value="warning">warning</option>
                    <option value="error">error</option>
                    <option value="critical">critical</option>
                  </NativeSelect>
                </div>
                <div className="space-y-1.5">
                  <Label>来源 (source)</Label>
                  <Input
                    placeholder="可选，如：deploy"
                    value={source}
                    onChange={(e) => setSource(e.target.value)}
                  />
                </div>
                <div className="space-y-1.5">
                  <Label>正文格式 (content_format)</Label>
                  <NativeSelect
                    value={contentFormat}
                    onChange={(e) => setContentFormat(e.target.value)}
                  >
                    <option value="">默认 (text)</option>
                    <option value="text">text</option>
                    <option value="markdown">markdown</option>
                  </NativeSelect>
                </div>
              </>
            )}
          </div>

          {supportsRoutes && (
            <DirectChannelPicker
              channels={channels}
              token={tokens.find(
                (item) => item.prefix && token.trim().startsWith(item.prefix),
              )}
              payload={payload}
              batch={endpoint.id === "batch"}
              onChange={setPayload}
            />
          )}

          {endpoint.payloadKind !== "none" && (
            <div className="space-y-1.5">
              <Label htmlFor="api-debug-body">{payloadLabel}</Label>
              <Textarea
                id="api-debug-body"
                spellCheck={false}
                className="min-h-[120px] font-mono text-xs"
                value={payload}
                onChange={(e) => setPayload(e.target.value)}
              />
            </div>
          )}

          <ErrorAlert message={error} />

          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="text-xs text-muted-foreground">
              {endpoint.id !== "status"
                ? "调用会创建真实消息并可能触发外部通道投递。"
                : "仅查询当前令牌拥有的消息。"}
            </p>
            <Button disabled={busy} onClick={() => void send()}>
              {busy ? (
                <Loader2 className="animate-spin" />
              ) : (
                <Play className="size-3.5" />
              )}
              {busy ? "调用中..." : "发送请求"}
            </Button>
          </div>

          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <div className="space-y-1.5">
              <div className="flex items-center justify-between">
                <h4 className="text-xs font-semibold">请求预览</h4>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  onClick={() => void copyText("request")}
                >
                  {copied === "request" ? <Check /> : <Copy />}
                </Button>
              </div>
              <pre className="max-h-60 overflow-auto rounded-lg border border-border bg-zinc-950 p-3 font-mono text-[11px] leading-relaxed text-zinc-100">
                {requestPreview}
              </pre>
            </div>

            <div className="space-y-1.5" aria-live="polite">
              <div className="flex items-center justify-between">
                <div className="flex items-center gap-2">
                  <h4 className="text-xs font-semibold">响应结果</h4>
                  {result && (
                    <Badge
                      variant={result.status < 400 ? "success" : "danger"}
                      className="font-mono tabular-nums"
                    >
                      {result.status} · {result.elapsed} ms
                    </Badge>
                  )}
                </div>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  disabled={!result}
                  onClick={() => void copyText("response")}
                >
                  {copied === "response" ? <Check /> : <Copy />}
                </Button>
              </div>
              <pre className="max-h-60 overflow-auto rounded-lg border border-border bg-zinc-950 p-3 font-mono text-[11px] leading-relaxed text-zinc-100">
                {responsePreview}
              </pre>
            </div>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

export function ApiGuide({ channels, tokens }: GuideProps) {
  const baseURL =
    typeof window !== "undefined"
      ? window.location.origin
      : "https://notifyrelay.example.com";
  const endpoints = React.useMemo(() => buildEndpoints(baseURL), [baseURL]);
  const [selectedID, setSelectedID] = React.useState<EndpointID>("simple-post");
  const [copiedKey, setCopiedKey] = React.useState("");
  const [debugEndpoint, setDebugEndpoint] =
    React.useState<GuideEndpoint | null>(null);

  const selected = endpoints.find((e) => e.id === selectedID) ?? endpoints[0]!;

  const copyCode = async (key: string, value: string) => {
    await navigator.clipboard.writeText(value);
    setCopiedKey(key);
    toast.success("代码已复制");
    window.setTimeout(() => setCopiedKey((k) => (k === key ? "" : k)), 1800);
  };

  const fields = selected.id.startsWith("simple")
    ? SIMPLE_FIELDS
    : selected.id === "single-text"
      ? PLAIN_TEXT_FIELDS
      : MESSAGE_FIELDS;

  return (
    <div className="space-y-4">
      <Card>
        <CardContent className="flex flex-col gap-2 py-4 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex items-start gap-3">
            <div className="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-md border border-border bg-muted text-foreground">
              <ExternalLink className="size-4" />
            </div>
            <div className="space-y-0.5">
              <p className="text-sm font-medium text-foreground">
                API Token 认证
              </p>
              <p className="text-xs text-muted-foreground">
                支持{" "}
                <code className="rounded bg-muted px-1 py-0.5 text-foreground">
                  Authorization: Bearer &lt;token&gt;
                </code>
                ；简化推送也可传 <code>token</code> 参数。基础地址：
                <code className="rounded bg-muted px-1 py-0.5 text-foreground">
                  {baseURL}
                </code>
              </p>
            </div>
          </div>
          <Badge variant="neutral" className="w-fit shrink-0">
            202 表示已持久化，异步投递
          </Badge>
        </CardContent>
      </Card>

      <div className="grid grid-cols-1 gap-5 lg:grid-cols-[260px_minmax(0,1fr)]">
        <nav
          aria-label="API 端点"
          className="h-fit space-y-1 rounded-lg border border-border bg-card p-2 dark:shadow-[var(--shadow-card)]"
        >
          <p className="px-2 py-1 text-[11px] font-semibold text-muted-foreground">
            消息 API
          </p>
          {endpoints.map((ep) => (
            <button
              key={ep.id}
              type="button"
              onClick={() => setSelectedID(ep.id)}
              className={cn(
                "relative flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-left transition-colors",
                ep.id === selectedID
                  ? "bg-indigo-50 text-indigo-900 dark:bg-blue-400/15 dark:text-foreground dark:ring-1 dark:ring-blue-400/25"
                  : "text-muted-foreground hover:bg-gray-100 hover:text-foreground dark:hover:bg-muted/60",
              )}
            >
              <MethodBadge method={ep.method} />
              <div className="min-w-0">
                <p className="truncate text-xs font-medium text-foreground">
                  {ep.name}
                </p>
                <p className="truncate font-mono text-[11px] text-muted-foreground">
                  {ep.path}
                </p>
              </div>
            </button>
          ))}
        </nav>

        <Card>
          <CardContent className="space-y-5 pt-5">
            <div className="flex flex-wrap items-start justify-between gap-3 border-b border-border pb-4">
              <div className="space-y-1.5">
                <div className="flex items-center gap-2">
                  <MethodBadge method={selected.method} />
                  <h2 className="text-base font-semibold text-foreground">
                    {selected.name}
                  </h2>
                </div>
                <code className="block text-xs text-muted-foreground">
                  {selected.path}
                </code>
                <p className="text-xs text-muted-foreground">
                  {selected.description}
                </p>
                <div className="pt-0.5">
                  <Badge variant="outline" className="text-[11px]">
                    需要权限：
                    <span className="font-mono">{selected.scope}</span>
                  </Badge>
                </div>
              </div>
              <Button
                variant="outline"
                size="sm"
                onClick={() => setDebugEndpoint(selected)}
              >
                <SquareTerminal className="size-3.5" />
                在线调试
              </Button>
            </div>

            {/* cURL */}
            <div className="space-y-2">
              <div className="flex items-center justify-between">
                <h3 className="text-xs font-semibold">cURL 示例</h3>
                <Button
                  variant="ghost"
                  size="icon-sm"
                  onClick={() =>
                    void copyCode(`${selected.id}-curl`, selected.curl)
                  }
                >
                  {copiedKey === `${selected.id}-curl` ? <Check /> : <Copy />}
                </Button>
              </div>
              <pre className="overflow-x-auto rounded-lg border border-border bg-zinc-950 p-3.5 font-mono text-xs leading-relaxed text-zinc-100">
                {selected.curl}
              </pre>
            </div>

            {/* Response */}
            <div className="space-y-2">
              <div className="flex items-center justify-between">
                <h3 className="text-xs font-semibold">
                  {selected.id === "status" ? "查询响应" : "已接收响应 (202)"}
                </h3>
                <Button
                  variant="ghost"
                  size="icon-sm"
                  onClick={() =>
                    void copyCode(`${selected.id}-resp`, selected.response)
                  }
                >
                  {copiedKey === `${selected.id}-resp` ? <Check /> : <Copy />}
                </Button>
              </div>
              <pre className="overflow-x-auto rounded-lg border border-border bg-zinc-950 p-3.5 font-mono text-xs leading-relaxed text-zinc-100">
                {selected.response}
              </pre>
            </div>

            {/* Fields */}
            {selected.id !== "status" && (
              <div className="space-y-2.5">
                <h3 className="text-xs font-semibold">请求字段</h3>
                <div className="overflow-hidden rounded-lg border border-border">
                  <table className="w-full text-left text-xs">
                    <tbody className="divide-y divide-border">
                      {fields.map(([field, type, desc]) => (
                        <tr key={field}>
                          <td className="w-40 bg-muted/30 px-3 py-2 font-mono font-medium text-foreground">
                            {field}
                          </td>
                          <td className="w-44 px-3 py-2 font-mono text-muted-foreground">
                            {type}
                          </td>
                          <td className="px-3 py-2 text-muted-foreground">
                            {desc}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>

                {(selected.id === "single" || selected.id === "batch") && (
                  <div className="space-y-2 rounded-lg border border-border bg-muted/30 px-3.5 py-2.5 text-xs text-muted-foreground">
                    <p>
                      以下示例均需要 <code>messages:send</code>
                      。批量提交时在每条消息中分别设置。
                    </p>
                    <p>
                      <strong className="text-foreground">按路由投递</strong>{" "}
                      路由选择通道和模板。
                    </p>
                    <code className="block break-all">
                      {'{"content":"告警","route_key":"ops"}'}
                    </code>
                    <p>
                      <strong className="text-foreground">仅直发</strong> 需{" "}
                      <code>messages:send:direct</code>。从允许列表复制
                      ID，系统自动选用模板。
                    </p>
                    <code className="block break-all">
                      {'{"content":"告警","channel_ids":["my-phone"]}'}
                    </code>
                    <p>
                      <strong className="text-foreground">
                        直发并应用路由
                      </strong>{" "}
                      额外需要 <code>messages:send:routes-and-direct</code>
                      。直发给手机，同时按规则通知值班群。相同通道和模板只投递一次。
                    </p>
                    <code className="block break-all">
                      {
                        '{"content":"告警","channel_ids":["my-phone"],"route_key":"ops","also_apply_routes":true}'
                      }
                    </code>
                  </div>
                )}

                {selected.id === "simple-get" && (
                  <div className="rounded-lg border border-amber-200 bg-amber-50/70 px-3.5 py-2.5 text-xs text-amber-800 dark:border-amber-500/25 dark:bg-amber-500/10 dark:text-amber-300">
                    <strong>GET 调用注意：</strong>
                    Token 和消息内容会进入 URL
                    与代理日志，自动化场景建议优先使用 POST。
                  </div>
                )}
              </div>
            )}

            {/* Error codes */}
            <div className="space-y-2.5">
              <h3 className="text-xs font-semibold">常见错误码</h3>
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                {ERROR_CODES.map(([code, desc]) => (
                  <div
                    key={code}
                    className="flex items-start gap-2.5 rounded-md border border-border bg-muted/20 px-3 py-2 text-xs"
                  >
                    <code className="shrink-0 font-semibold text-foreground">
                      {code}
                    </code>
                    <span className="text-muted-foreground">{desc}</span>
                  </div>
                ))}
              </div>
            </div>
          </CardContent>
        </Card>
      </div>

      {debugEndpoint && (
        <ApiCallDialog
          channels={channels}
          tokens={tokens}
          endpoint={debugEndpoint}
          onClose={() => setDebugEndpoint(null)}
        />
      )}
    </div>
  );
}
