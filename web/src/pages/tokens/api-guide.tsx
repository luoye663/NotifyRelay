import { useLocale, tr } from "@/i18n";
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
import { MoreFields, RequestFields, ShowAllFields } from "./request-fields";
import { useTokenView } from "./use-token-view";
import {
  jsonError,
  mergeRequiredPayload,
  parseMetadata,
  requiredPayload,
  simpleError,
  type ApiVersion,
  type FieldDraft,
} from "./debug-payload";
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
  examplePayload: string;
  curl: string;
  response: string;
}

const messageFields = () => [
  ["title", "string", tr("tokens.optionalUpToCharacters")],
  ["content", "string", tr("tokens.requiredUpToKibInUtf")],
  ["content_format", "text | markdown", tr("tokens.defaultsToText")],
  [
    "level",
    "debug | info | success | warning | error | critical",
    tr("tokens.defaultsToInfo"),
  ],
  ["source", "string", tr("tokens.optionalSourceIdentifierUpToCharacters")],
  ["route_key", "string", tr("tokens.upToCharactersDefaultsToThe")],
  ["group_key", "string", tr("tokens.clientsGroupBySourceAndThis")],
  ["url", "string", tr("tokens.optionalHttpOrHttpsUrlUp")],
  ["tags", "string[]", tr("tokens.optionalUpToTagsOfCharacters")],
  ["metadata", "object", tr("tokens.optionalUpToKibAndLevels")],
  ["idempotency_key", "string", tr("tokens.idempotencyKeyScopedToThisToken")],
  ["scheduled_at", "RFC 3339", tr("tokens.optionalUpToDaysAhead")],
  ["expires_at", "RFC 3339", tr("tokens.optionalAfterScheduledDelivery")],
  ["channel_ids", "string[]", tr("tokens.optionalUseAnAllowedChannelShort")],
];

const simpleFields = () => [
  ["token", "string", tr("tokens.provideTheTokenParameterOrBearer")],
  ["title", "string", tr("tokens.optionalUpToCharacters")],
  ["content", "string", tr("tokens.requiredNonemptyUpToKibIn")],
  ["route_key", "string", tr("tokens.upToCharactersDefaultsToThe")],
  ["group_key", "string", tr("tokens.clientGroupingKeyUpToCharacters")],
];

const plainTextFields = () => [
  ["Body", "text/plain", tr("tokens.requiredRawRequestBodyIsThe")],
  ["Idempotency-Key", "header", tr("tokens.optionalIdempotencyKeyUpToBytes")],
  [
    "title / X-Title",
    "query / header",
    tr("tokens.optionalUpToCharactersUseUrl"),
  ],
  [
    "route_key / X-Route-Key",
    "query / header",
    tr("tokens.upToCharactersDefaultsToThe"),
  ],
  [
    "group_key / X-Group-Key",
    "query / header",
    tr("tokens.clientGroupingKeyUpToCharacters"),
  ],
  [
    "level / X-Level",
    "query / header",
    tr("tokens.debugInfoSuccessWarningErrorOr"),
  ],
  [
    "source / X-Source",
    "query / header",
    tr("tokens.optionalSourceIdentifierUpToCharacters"),
  ],
  [
    "content_format / X-Content-Format",
    "query / header",
    tr("tokens.textOrMarkdownDefaultText"),
  ],
];

function requestFields(id: EndpointID, version: ApiVersion) {
  if (id === "status") return [];
  if (id === "simple-get" || id === "simple-post") return simpleFields();
  if (id === "single-text") return plainTextFields();

  const fields = [...messageFields()];
  if (id === "batch") {
    fields.unshift(
      [
        "atomic",
        "boolean",
        version === "v2"
          ? tr("tokens.defaultsToTrueAtomicSubmissionOnly")
          : tr("tokens.requiredMustBeTrue"),
      ],
      [
        "messages",
        "object[]",
        tr("tokens.requiredMessagesSetTheFollowingFields"),
      ],
    );
  } else {
    fields.unshift([
      "Idempotency-Key",
      "header",
      tr("tokens.optionalMustMatchIdempotencyKeyIn"),
    ]);
  }
  fields.push(
    version === "v2"
      ? [
          "target_mode",
          "routes | direct | both",
          tr("tokens.useDirectOrBothWhenSpecifying"),
        ]
      : ["also_apply_routes", "boolean", tr("tokens.setToTrueToAlsoApply")],
  );
  return fields;
}

const errorCodes = () => [
  ["400", tr("tokens.invalidRequestJsonOrQuery")],
  ["401", tr("tokens.invalidDisabledRevokedOrExpiredToken")],
  ["403", tr("tokens.insufficientPermissionsInvalidOrUnauthorizedChannel")],
  ["409", tr("tokens.idempotencyConflictClosedDigestWindowOr")],
  ["422", tr("tokens.fieldValidationFailedNoMatchingRoute")],
  ["429 / 503", tr("tokens.waitAccordingToRetryAfterBefore")],
];

function buildEndpoints(baseURL: string, version: ApiVersion): GuideEndpoint[] {
  const prefix = `/api/${version}`;
  const batchPayload = JSON.stringify(
    {
      ...(version === "v1" ? { atomic: true } : {}),
      messages: [
        {
          title: tr("tokens.agentOffline"),
          content: tr("tokens.workerFailedItsHealthCheck"),
          level: "error",
          source: "monitor",
          route_key: "infrastructure",
        },
      ],
    },
    null,
    2,
  );
  return [
    {
      id: "simple-post",
      method: "POST",
      path: `${prefix}/push`,
      name: tr("tokens.simplePush"),
      scope: "messages:send",
      description: tr("tokens.submitAUrlEncodedTitleBody"),
      payloadKind: "form",
      examplePayload: tr("tokens.titleDeploymentCompleteContentOrdersApi"),
      curl: tr("tokens.curlRequestPostPushHeaderAuthorization", {
        value1: baseURL,
        value2: prefix,
      }),
      response: `{\n  "data": {\n    "message_id": "01JZ...",\n    "status": "routed",\n    "delivery_count": 2,\n    "digest_target_count": 0,\n    "deduplicated": false\n  },\n  "request_id": "01JZ..."\n}`,
    },
    {
      id: "simple-get",
      method: "GET",
      path: `${prefix}/push`,
      name: tr("tokens.simplePushGet"),
      scope: "messages:send",
      description: tr("tokens.useQueryParametersForClientsLimited"),
      payloadKind: "form",
      examplePayload: tr("tokens.titleAgentRecoveredContentWorkerPassed"),
      curl: tr("tokens.curlGetPushHeaderAuthorizationBearer", {
        value1: baseURL,
        value2: prefix,
      }),
      response: `{\n  "data": {\n    "message_id": "01JZ...",\n    "status": "routed",\n    "delivery_count": 1,\n    "digest_target_count": 0,\n    "deduplicated": false\n  },\n  "request_id": "01JZ..."\n}`,
    },
    {
      id: "single",
      method: "POST",
      path: `${prefix}/messages`,
      name: tr("tokens.sendOneMessage"),
      scope: "messages:send",
      description: tr("tokens.acceptsOneMessageReturnsAfterSaving"),
      payloadKind: "json",
      examplePayload: tr("tokens.titleDeploymentCompleteContentOrdersApi2"),
      curl: tr("tokens.curlRequestPostMessagesHeaderAuthorization", {
        value1: baseURL,
        value2: prefix,
      }),
      response: `{\n  "data": {\n    "message_id": "01JZ...",\n    "status": "routed",\n    "delivery_count": 2,\n    "digest_target_count": 0,\n    "deduplicated": false\n  },\n  "request_id": "01JZ..."\n}`,
    },
    {
      id: "single-text",
      method: "POST",
      path: `${prefix}/messages`,
      name: tr("tokens.sendPlainText"),
      scope: "messages:send",
      description: tr("tokens.useContentTypeTextPlainFor"),
      payloadKind: "text",
      examplePayload: tr("tokens.ordersApiWasDeployedSuccessfullyAll"),
      curl: tr("tokens.curlRequestPostMessagesTitleDeployment", {
        value1: baseURL,
        value2: prefix,
      }),
      response: `{\n  "data": {\n    "message_id": "01JZ...",\n    "status": "routed",\n    "delivery_count": 2,\n    "digest_target_count": 0,\n    "deduplicated": false\n  },\n  "request_id": "01JZ..."\n}`,
    },
    {
      id: "batch",
      method: "POST",
      path: `${prefix}/messages/batch`,
      name: tr("tokens.batchSend"),
      scope: "messages:send",
      description: tr("tokens.submitToMessagesAtomicallyAnyFailure"),
      payloadKind: "json",
      examplePayload: batchPayload,
      curl: `curl --request POST '${baseURL}${prefix}/messages/batch' \\\n  --header "Authorization: Bearer \${NOTIFYRELAY_TOKEN}" \\\n  --header 'Content-Type: application/json' \\\n  --data '${batchPayload}'`,
      response: `{\n  "data": {\n    "items": [\n      {"message_id": "01JZ...", "status": "routed", "delivery_count": 1, "digest_target_count": 0, "deduplicated": false}\n    ]\n  },\n  "request_id": "01JZ..."\n}`,
    },
    {
      id: "status",
      method: "GET",
      path: `${prefix}/messages/{id}`,
      name: tr("common.queryMessageStatus"),
      scope: "messages:read:self",
      description: tr("tokens.lookUpMessagesCreatedByThis"),
      payloadKind: "none",
      examplePayload: "",
      curl: `curl --request GET "${baseURL}${prefix}/messages/\${MESSAGE_ID}" \\\n  --header "Authorization: Bearer \${NOTIFYRELAY_TOKEN}"`,
      response: `{\n  "data": {\n    "message_id": "01JZ...",\n    "status": "completed",\n    "delivery_count": 2,\n    "digest_target_count": 0,\n    "delivery_summary": {"pending": 0, "processing": 0, "retry": 0, "succeeded": 2, "dead": 0, "cancelled": 0, "skipped": 0},\n    "created_at": "2026-08-02T10:30:00Z",\n    "updated_at": "2026-08-02T10:30:03Z"\n  },\n  "request_id": "01JZ..."\n}`,
    },
  ];
}

function MethodBadge({ method }: { method: "GET" | "POST" }) {
  return (
    <Badge
      variant={method === "GET" ? "info" : "success"}
      className="min-w-12 justify-center font-mono font-semibold"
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
  version,
  endpoint,
  onClose,
}: GuideProps & {
  version: ApiVersion;
  endpoint: GuideEndpoint;
  onClose: () => void;
}) {
  useLocale();
  const paramsKey = `notifyrelay_api_debug_params:${version === "v1" ? "" : "v2:"}${endpoint.id}`;
  const [token, setToken] = React.useState(() => {
    try {
      return window.sessionStorage?.getItem(TOKEN_STORAGE_KEY) ?? "";
    } catch {
      return "";
    }
  });
  const [showToken, setShowToken] = React.useState(false);

  const emptyPayload =
    endpoint.id === "single"
      ? "{}"
      : endpoint.id === "batch"
        ? JSON.stringify(
            { ...(version === "v1" ? { atomic: true } : {}), messages: [{}] },
            null,
            2,
          )
        : "";
  const initial = React.useMemo(() => {
    const defaults = {
      payload: emptyPayload,
      messageID: "",
      idempotencyKey: "",
      title: "",
      routeKey: "",
      groupKey: "",
      level: "",
      source: "",
      contentFormat: "",
    };
    try {
      const raw = window.sessionStorage?.getItem(paramsKey);
      if (!raw) return defaults;
      const parsed = JSON.parse(raw) as Partial<typeof defaults> & {
        draftFormat?: number;
      };
      // 旧版打开弹窗就会缓存完整示例。只移除原样保存的示例，保留用户改过的草稿。
      if (!parsed.draftFormat && parsed.payload === endpoint.examplePayload)
        parsed.payload = emptyPayload;
      return { ...defaults, ...parsed };
    } catch {
      return defaults;
    }
  }, [emptyPayload, endpoint.examplePayload, paramsKey]);

  const [fullPayload, setFullPayload] = React.useState(initial.payload);
  const [requiredInput, setRequiredInput] = React.useState<string | null>(null);
  const [showRaw, setShowRaw] = React.useState(false);
  const [fields, setFields] = useTokenView("fields", ["required", "all"]);
  const requiredOnly = fields === "required";
  const panelRef = React.useRef<HTMLDivElement>(null);
  const editorRef = React.useRef<HTMLDivElement>(null);
  // 仅保留尚在输入中的分隔符和元数据文本。手改原文后以原文为准。
  const [draft, setDraft] = React.useState<FieldDraft>({});
  const invalidMetadata =
    !requiredOnly && !!draft.metadata?.trim() && !parseMetadata(draft.metadata);
  const responseRef = React.useRef<HTMLDivElement>(null);
  const [messageID, setMessageID] = React.useState(initial.messageID);
  const [idempotencyKey, setIdempotencyKey] = React.useState(
    initial.idempotencyKey,
  );
  const [title, setTitle] = React.useState(initial.title);
  const [routeKey, setRouteKey] = React.useState(initial.routeKey);
  const [groupKey, setGroupKey] = React.useState(initial.groupKey);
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
    messageIds: string[];
    elapsed: number;
    headers: string;
    body: string;
  } | null>(null);
  const [copied, setCopied] = React.useState<
    "request" | "response" | "body" | ""
  >("");

  const controllerRef = React.useRef<AbortController | undefined>(undefined);

  const supportsFields =
    endpoint.payloadKind === "json" || endpoint.payloadKind === "form";
  const simple = endpoint.payloadKind === "form";
  const batch = endpoint.id === "batch";
  // 表单始终维护完整草稿。编辑器、复制、预览和发送统一使用当前模式的请求。
  const projected = React.useMemo(
    () =>
      requiredOnly && supportsFields
        ? requiredPayload(requiredInput ?? fullPayload, simple, batch, version)
        : fullPayload,
    [
      requiredOnly,
      supportsFields,
      requiredInput,
      fullPayload,
      simple,
      batch,
      version,
    ],
  );
  const payload = projected ?? "";
  const invalidProjection = projected === null;
  React.useEffect(() => {
    if (result) responseRef.current?.scrollIntoView?.({ block: "nearest" });
  }, [result]);
  const supportsIdempotency =
    endpoint.id === "single" || endpoint.id === "single-text";
  const showIdempotency = supportsIdempotency && !requiredOnly;
  const headerKey = showIdempotency ? idempotencyKey.trim() : "";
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
          draftFormat: 2,
          payload: fullPayload,
          messageID,
          idempotencyKey,
          title,
          routeKey,
          groupKey,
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
    fullPayload,
    messageID,
    idempotencyKey,
    title,
    routeKey,
    groupKey,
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
      if (routeKey.trim()) query.set("route_key", routeKey.trim());
      if (!requiredOnly) {
        if (title) query.set("title", title);
        if (groupKey.trim()) query.set("group_key", groupKey.trim());
        if (level) query.set("level", level);
        if (source.trim()) query.set("source", source.trim());
        if (contentFormat) query.set("content_format", contentFormat);
      }
    }
    return `${resolvedPath}${query.size ? `?${query}` : ""}`;
  }, [
    endpoint.id,
    payload,
    supportsPlainText,
    requiredOnly,
    title,
    routeKey,
    groupKey,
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
    if (headerKey) headers.push(`Idempotency-Key: ${headerKey}`);
    const lines = [`${endpoint.method} ${requestURL} HTTP/1.1`, ...headers];
    if (endpoint.method !== "GET" && endpoint.payloadKind !== "none") {
      lines.push("", payload);
    }
    return lines.join("\n");
  }, [
    endpoint.id,
    endpoint.method,
    endpoint.payloadKind,
    headerKey,
    payload,
    requestURL,
  ]);

  const responsePreview = result
    ? [
        `HTTP ${result.status} ${result.statusText}`.trim(),
        result.headers,
        "",
        result.body,
      ].join("\n")
    : tr("tokens.noRequestSentYet");

  const validate = () => {
    if (!token.trim()) return tr("tokens.enterApiToken");
    if (endpoint.id === "status" && !messageID.trim())
      return tr("tokens.enterMessageId");
    if (endpoint.payloadKind === "json") {
      return jsonError(payload, batch, version, headerKey);
    }
    if (endpoint.payloadKind === "form") {
      const values = new URLSearchParams(payload);
      if (!values.get("content"))
        return tr("tokens.formFieldContentCannotBeEmpty");
      return simpleError(values);
    }
    if (endpoint.payloadKind === "text" && !payload)
      return tr("tokens.plainTextBodyCannotBeEmpty");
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
      if (headerKey) headers.set("Idempotency-Key", headerKey);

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
      let pretty = rawBody || tr("tokens.emptyResponse");
      const messageIds = new Set<string>();
      try {
        const parsed = JSON.parse(rawBody);
        pretty = JSON.stringify(parsed, null, 2);
        if (response.ok) {
          const data = parsed?.data;
          for (const item of Array.isArray(data?.items) ? data.items : [data]) {
            if (typeof item?.message_id === "string" && item.message_id)
              messageIds.add(item.message_id);
          }
        }
      } catch {
        // keep raw
      }
      setResult({
        status: response.status,
        messageIds: [...messageIds],
        statusText: response.statusText,
        elapsed: Math.round(performance.now() - started),
        headers: respHeaders || tr("tokens.noResponseHeadersToDisplay"),
        body: pretty,
      });
    } catch {
      setError(
        controller.signal.aborted
          ? tr("tokens.requestCancelledOrTimedOutAfter")
          : tr("common.cannotConnectToNotifyrelay"),
      );
    } finally {
      window.clearTimeout(timer);
      controllerRef.current = undefined;
      setBusy(false);
    }
  };

  function showFields(onlyRequired: boolean) {
    if (requiredOnly !== onlyRequired)
      setFields(onlyRequired ? "required" : "all");
    setRequiredInput(null);
    setError("");
    setShowRaw(false);
    // 新展开的标题和请求头位于正文上方，窄屏滚动后也应能立即看到。
    if (panelRef.current) panelRef.current.scrollTop = 0;
  }

  function editPayload(text: string) {
    setError("");
    setDraft({});
    if (requiredOnly && supportsFields) {
      // 原文未输入完整时暂停回写，避免覆盖完整草稿的直发设置和其他选填字段。
      setRequiredInput(text);
      const merged = mergeRequiredPayload(
        fullPayload,
        text,
        simple,
        batch,
        version,
      );
      if (merged !== null) setFullPayload(merged);
    } else {
      setFullPayload(text);
    }
  }

  const resetParams = () => {
    setFullPayload(emptyPayload);
    showFields(requiredOnly);
    setDraft({});
    setMessageID("");
    setIdempotencyKey("");
    setTitle("");
    setRouteKey("");
    setGroupKey("");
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

  const copyText = async (kind: "request" | "response" | "body") => {
    await navigator.clipboard.writeText(
      kind === "body"
        ? payload
        : kind === "request"
          ? requestPreview
          : responsePreview,
    );
    setCopied(kind);
    toast.success(
      kind === "body"
        ? tr("tokens.requestParametersCopied")
        : kind === "request"
          ? tr("tokens.requestCopied")
          : tr("tokens.responseCopied"),
    );
    window.setTimeout(() => setCopied((c) => (c === kind ? "" : c)), 1800);
  };

  const payloadLabel =
    endpoint.id === "simple-get"
      ? tr("tokens.queryParameters")
      : endpoint.payloadKind === "form"
        ? tr("tokens.formBody")
        : endpoint.payloadKind === "text"
          ? tr("tokens.plainTextBody")
          : tr("tokens.jsonBody");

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
      <DialogContent className="flex max-h-[92dvh] max-w-5xl flex-col overflow-hidden p-0">
        <DialogHeader className="shrink-0 border-b border-border py-3 pl-4 pr-14 sm:pl-6">
          <div className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1 md:flex">
            <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1">
              <MethodBadge method={endpoint.method} />
              <DialogTitle className="text-base">{endpoint.name}</DialogTitle>
              <code className="break-all text-xs text-muted-foreground">
                {endpoint.path}
              </code>
            </div>
            {endpoint.payloadKind !== "none" && (
              <div
                role="radiogroup"
                aria-label={tr("tokens.showRequestFields")}
                className="col-span-2 row-start-2 flex w-fit shrink-0 items-center rounded-lg border border-border bg-muted p-0.5 text-xs"
              >
                {[true, false].map((only) => (
                  <label
                    key={String(only)}
                    className="flex h-8 cursor-pointer items-center gap-1.5 rounded-md px-2 font-medium text-muted-foreground transition-colors hover:text-foreground has-checked:bg-card has-checked:text-foreground has-checked:shadow-sm"
                  >
                    <input
                      type="radio"
                      name="debug-fields"
                      value={only ? "required" : "all"}
                      className="size-3.5 cursor-pointer accent-primary"
                      checked={requiredOnly === only}
                      onChange={() => showFields(only)}
                    />
                    {only
                      ? tr("tokens.requiredFieldsOnly")
                      : tr("tokens.allFields")}
                  </label>
                ))}
              </div>
            )}
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={busy}
              onClick={resetParams}
            >
              <RotateCcw className="size-3.5" />
              <span className="max-[370px]:sr-only">
                {tr("tokens.resetParameters")}
              </span>
            </Button>
          </div>
        </DialogHeader>

        <div
          ref={panelRef}
          className="min-h-0 space-y-4 overflow-y-auto px-4 py-4 sm:px-6"
        >
          <div
            className={cn(
              "grid min-w-0 gap-3 border-b border-border pb-4",
              showIdempotency || endpoint.id === "status" || supportsPlainText
                ? "sm:grid-cols-2"
                : "grid-cols-1",
            )}
          >
            <div className="min-w-0 space-y-1.5">
              <Label htmlFor="api-debug-token">
                API Token{" "}
                <span className="ml-1 text-caption text-destructive">
                  {tr("templates.required")}
                </span>
              </Label>
              <div className="flex items-center gap-1.5">
                <Input
                  id="api-debug-token"
                  required
                  type={showToken ? "text" : "password"}
                  autoComplete="off"
                  placeholder={tr("tokens.pasteFullApiToken")}
                  className="font-mono text-xs"
                  value={token}
                  onChange={(e) => {
                    setToken(e.target.value);
                    setError("");
                  }}
                />
                <Button
                  type="button"
                  variant="outline"
                  size="icon"
                  aria-label={
                    showToken ? tr("tokens.hideToken") : tr("tokens.showToken")
                  }
                  onClick={() => setShowToken((v) => !v)}
                >
                  {showToken ? <EyeOff /> : <Eye />}
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="icon"
                  aria-label={tr("tokens.clearToken")}
                  disabled={!token}
                  onClick={() => {
                    setToken("");
                    setShowToken(false);
                  }}
                >
                  <Trash2 />
                </Button>
              </div>
              <p className="text-caption text-muted-foreground">
                {tr("tokens.theTokenStaysInThisTab")}
                {requiredOnly &&
                  idempotencyKey.trim() &&
                  tr("tokens.noIdempotencyHeaderWillBeSent")}
              </p>
            </div>

            {endpoint.id === "status" && (
              <div className="space-y-1.5">
                <Label htmlFor="api-debug-id">
                  {tr("common.messageId")}{" "}
                  <span className="ml-1 text-caption text-destructive">
                    {tr("templates.required")}
                  </span>
                </Label>
                <Input
                  required
                  id="api-debug-id"
                  className="font-mono text-xs"
                  placeholder={tr("tokens.eGJz")}
                  value={messageID}
                  onChange={(e) => setMessageID(e.target.value)}
                />
              </div>
            )}

            {showIdempotency && (
              <div className="space-y-1.5">
                <Label htmlFor="api-debug-key">
                  Idempotency-Key{" "}
                  <span className="ml-1 text-caption text-muted-foreground">
                    {tr("tokens.requestHeaderOptional")}
                  </span>
                </Label>
                <Input
                  id="api-debug-key"
                  className="font-mono text-xs"
                  placeholder={tr("tokens.optional")}
                  value={idempotencyKey}
                  onChange={(e) => {
                    setIdempotencyKey(e.target.value);
                    setError("");
                  }}
                />
              </div>
            )}

            {supportsPlainText && (
              <>
                {!requiredOnly && (
                  <div className="space-y-1.5">
                    <Label htmlFor="api-debug-title">
                      {tr("tokens.titleTitle")}
                    </Label>
                    <Input
                      id="api-debug-title"
                      placeholder={tr("tokens.optionalEGDeploymentComplete")}
                      value={title}
                      onChange={(e) => setTitle(e.target.value)}
                    />
                  </div>
                )}
                <div className="space-y-1.5">
                  <Label htmlFor="api-debug-route">
                    {tr("tokens.routeKeyRouteKey")}
                  </Label>
                  <Input
                    id="api-debug-route"
                    className="font-mono text-xs"
                    placeholder={tr("tokens.optionalDefaultsToTheTokenSetting")}
                    value={routeKey}
                    onChange={(e) => setRouteKey(e.target.value)}
                  />
                </div>
                <MoreFields
                  hidden={requiredOnly}
                  count={
                    [groupKey, level, source, contentFormat].filter(Boolean)
                      .length
                  }
                  hint={tr("tokens.groupingLevelSourceAndFormat")}
                >
                  <div className="space-y-1.5">
                    <Label htmlFor="api-debug-group-key">
                      {tr("tokens.groupKeyGroupKey")}
                    </Label>
                    <Input
                      id="api-debug-group-key"
                      placeholder={tr("tokens.optionalEGHostCpu")}
                      value={groupKey}
                      onChange={(e) => setGroupKey(e.target.value)}
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="api-debug-level">
                      {tr("tokens.levelLevel")}
                    </Label>
                    <NativeSelect
                      id="api-debug-level"
                      value={level}
                      onChange={(e) => setLevel(e.target.value)}
                    >
                      <option value="">{tr("tokens.defaultInfo")}</option>
                      <option value="debug">debug</option>
                      <option value="info">info</option>
                      <option value="success">success</option>
                      <option value="warning">warning</option>
                      <option value="error">error</option>
                      <option value="critical">critical</option>
                    </NativeSelect>
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="api-debug-source">
                      {tr("tokens.sourceSource")}
                    </Label>
                    <Input
                      id="api-debug-source"
                      placeholder={tr("tokens.optionalEGDeploy")}
                      value={source}
                      onChange={(e) => setSource(e.target.value)}
                    />
                  </div>
                  <div className="space-y-1.5">
                    <Label htmlFor="api-debug-format">
                      {tr("tokens.bodyFormatContentFormat")}
                    </Label>
                    <NativeSelect
                      id="api-debug-format"
                      value={contentFormat}
                      onChange={(e) => setContentFormat(e.target.value)}
                    >
                      <option value="">{tr("tokens.defaultText")}</option>
                      <option value="text">text</option>
                      <option value="markdown">markdown</option>
                    </NativeSelect>
                  </div>
                </MoreFields>
              </>
            )}
          </div>

          {endpoint.payloadKind !== "none" && (
            <div
              ref={editorRef}
              className={cn(
                supportsFields &&
                  "grid min-w-0 grid-cols-1 items-start gap-2 md:grid-cols-2 md:gap-5",
              )}
            >
              {supportsFields && (
                <>
                  <div className="sticky top-0 z-10 bg-card py-1 md:hidden">
                    <div
                      role="group"
                      aria-label={tr("tokens.editMode")}
                      className="flex rounded-lg bg-muted p-1"
                    >
                      {[false, true].map((raw) => (
                        <button
                          key={String(raw)}
                          type="button"
                          aria-pressed={showRaw === raw}
                          className="flex-1 rounded-md px-2 py-1.5 text-xs font-medium text-muted-foreground aria-pressed:bg-card aria-pressed:text-foreground aria-pressed:shadow-sm"
                          onClick={() => {
                            setShowRaw(raw);
                            editorRef.current?.scrollIntoView?.({
                              block: "start",
                            });
                          }}
                        >
                          {raw ? payloadLabel : tr("tokens.formFields")}
                        </button>
                      ))}
                    </div>
                  </div>
                  <div className={cn("min-w-0", showRaw && "hidden md:block")}>
                    <RequestFields
                      version={version}
                      requiredOnly={requiredOnly}
                      onShowAll={() => showFields(false)}
                      channels={channels}
                      token={tokens.find(
                        (item) =>
                          item.prefix && token.trim().startsWith(item.prefix),
                      )}
                      payload={
                        invalidProjection && requiredInput !== null
                          ? requiredInput
                          : fullPayload
                      }
                      simple={simple}
                      batch={batch}
                      draft={draft}
                      invalidMetadata={invalidMetadata}
                      setDraft={setDraft}
                      onChange={(next) => {
                        setRequiredInput(null);
                        setFullPayload(next);
                        setError("");
                      }}
                    />
                  </div>
                </>
              )}
              <div
                className={cn(
                  "min-w-0 space-y-2",
                  supportsFields && "md:sticky md:top-2",
                  supportsFields && !showRaw && "hidden md:block",
                )}
              >
                <div className="flex items-center justify-between gap-2">
                  <Label
                    htmlFor="api-debug-body"
                    className="text-sm font-semibold"
                  >
                    {payloadLabel}
                  </Label>
                  <div className="flex items-center gap-2">
                    {supportsFields ? (
                      <span className="text-caption text-muted-foreground">
                        {tr("tokens.editable")}
                      </span>
                    ) : (
                      <span className="text-xs text-destructive">
                        {tr("templates.required")}
                      </span>
                    )}
                    <Button
                      aria-label={tr("tokens.copyRequestParameters")}
                      title={tr("tokens.copyRequestParameters")}
                      type="button"
                      variant="ghost"
                      size="icon-sm"
                      onClick={() => void copyText("body")}
                    >
                      {copied === "body" ? <Check /> : <Copy />}
                    </Button>
                  </div>
                </div>
                <Textarea
                  id="api-debug-body"
                  spellCheck={false}
                  required={supportsPlainText}
                  className={cn(
                    "min-h-[120px] font-mono text-xs leading-relaxed",
                    supportsFields && "h-56 bg-muted/30",
                    endpoint.payloadKind === "json" &&
                      "h-[clamp(15rem,40dvh,25rem)]",
                  )}
                  value={invalidProjection ? (requiredInput ?? "") : payload}
                  onChange={(e) => editPayload(e.target.value)}
                />
                {supportsFields && (
                  <p className="text-caption text-muted-foreground">
                    {requiredOnly
                      ? tr("tokens.onlyTheBodyAndAnyEntered")
                      : tr("tokens.generatedFromTheFieldsClearA")}
                  </p>
                )}
                {supportsPlainText && requiredOnly && (
                  <ShowAllFields
                    onClick={() => showFields(false)}
                    hint={
                      title || groupKey || level || source || contentFormat
                        ? tr("tokens.optionalFieldsExcluded")
                        : tr("tokens.titleFormatLevelAndMore")
                    }
                  />
                )}
              </div>
            </div>
          )}

          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <div className="min-w-0 space-y-1.5">
              <div className="flex items-center justify-between">
                <h4 className="text-xs font-semibold">
                  {tr("tokens.requestPreview")}
                </h4>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  onClick={() => void copyText("request")}
                >
                  {copied === "request" ? <Check /> : <Copy />}
                </Button>
              </div>
              <pre className="max-h-60 overflow-auto rounded-lg border border-border bg-zinc-950 p-3 font-mono text-caption leading-relaxed text-zinc-100">
                {requestPreview}
              </pre>
            </div>

            <div
              className="min-w-0 space-y-1.5"
              ref={responseRef}
              aria-live="polite"
            >
              <div className="flex items-center justify-between">
                <div className="flex items-center gap-2">
                  <h4 className="text-xs font-semibold">
                    {tr("tokens.response")}
                  </h4>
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
              {result?.messageIds.map((id) => (
                <div
                  key={id}
                  className="flex flex-wrap items-center gap-3 text-xs"
                >
                  <code className="break-all">{id}</code>
                  <a
                    className="text-primary hover:underline"
                    href={`/messages?detail=${encodeURIComponent(id)}`}
                  >
                    {tr("messages.messageDetails")}
                  </a>
                  <a
                    className="text-primary hover:underline"
                    href={`/deliveries?message_id=${encodeURIComponent(id)}`}
                  >
                    {tr("tokens.relatedDeliveries")}
                  </a>
                </div>
              ))}
              <pre className="max-h-60 overflow-auto rounded-lg border border-border bg-zinc-950 p-3 font-mono text-caption leading-relaxed text-zinc-100">
                {responsePreview}
              </pre>
            </div>
          </div>
        </div>
        <div className="shrink-0 space-y-2 border-t border-border px-4 py-3 sm:px-6">
          <ErrorAlert message={error} />
          <div className="flex items-center justify-between gap-3">
            {invalidProjection || invalidMetadata ? (
              <p role="alert" className="text-xs text-destructive">
                {invalidProjection
                  ? requiredInput === null
                    ? tr("tokens.switchToAllFieldsToCorrect")
                    : tr("tokens.correctRequestParametersBeforeSending")
                  : tr("tokens.correctOrClearMetadataBeforeSending")}
              </p>
            ) : (
              <p className="text-caption text-muted-foreground">
                {endpoint.id !== "status"
                  ? tr("tokens.sendingMayTriggerRealNotifications")
                  : tr("tokens.onlyMessagesOwnedByThisToken")}
              </p>
            )}
            <Button
              disabled={busy || invalidMetadata || invalidProjection}
              onClick={() => void send()}
            >
              {busy ? (
                <Loader2 className="animate-spin" />
              ) : (
                <Play className="size-3.5" />
              )}
              {busy ? tr("tokens.sending") : tr("tokens.sendRequest")}
            </Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

export function ApiGuide({ channels, tokens }: GuideProps) {
  useLocale();
  const baseURL =
    typeof window !== "undefined"
      ? window.location.origin
      : "https://notifyrelay.example.com";
  const [version, setVersion] = useTokenView("version", ["v2", "v1"]);
  const endpoints = buildEndpoints(baseURL, version);
  const [selectedID, setSelectedID] = useTokenView(
    "endpoint",
    endpoints.map((endpoint) => endpoint.id),
  );
  const [copiedKey, setCopiedKey] = React.useState("");
  const [debugEndpoint, setDebugEndpoint] =
    React.useState<GuideEndpoint | null>(null);

  const selected = endpoints.find((e) => e.id === selectedID) ?? endpoints[0]!;

  const copyCode = async (key: string, value: string) => {
    await navigator.clipboard.writeText(value);
    setCopiedKey(key);
    toast.success(tr("tokens.codeCopied"));
    window.setTimeout(() => setCopiedKey((k) => (k === key ? "" : k)), 1800);
  };

  const fields = requestFields(selected.id, version);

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
                {tr("tokens.apiTokenAuthentication")}
              </p>
              <p className="text-xs text-muted-foreground">
                {tr("tokens.supports")}{" "}
                <code className="rounded bg-muted px-1 py-0.5 text-foreground">
                  Authorization: Bearer &lt;token&gt;
                </code>
                {tr("tokens.simplePushAlsoAcceptsThe")} <code>token</code>{" "}
                {tr("tokens.parameterBaseUrl")}
                <code className="rounded bg-muted px-1 py-0.5 text-foreground">
                  {baseURL}
                </code>
              </p>
            </div>
          </div>
          <div className="flex shrink-0 flex-wrap items-center gap-2 sm:flex-col sm:items-end xl:flex-row xl:items-center xl:gap-3">
            <Badge variant="neutral" className="w-fit shrink-0">
              {tr("tokens.meansSavedForAsynchronousDelivery")}
            </Badge>
            <div className="w-36 sm:w-40">
              <NativeSelect
                aria-label={tr("tokens.apiVersion")}
                value={version}
                onChange={(event) => setVersion(event.target.value)}
              >
                <option value="v2">{tr("tokens.vRecommended")}</option>
                <option value="v1">v1</option>
              </NativeSelect>
            </div>
          </div>
        </CardContent>
      </Card>

      <div className="grid grid-cols-1 gap-5 lg:grid-cols-[260px_minmax(0,1fr)]">
        <nav
          aria-label={tr("tokens.apiEndpoint")}
          className="h-fit space-y-1 rounded-lg border border-border bg-card p-2 dark:shadow-[var(--shadow-card)]"
        >
          <p className="px-2 py-1 text-caption font-semibold text-muted-foreground">
            {tr("tokens.messageApi")}
          </p>
          {endpoints.map((ep) => (
            <button
              key={ep.id}
              type="button"
              aria-current={ep.id === selected.id ? "true" : undefined}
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
                <p className="truncate font-mono text-caption text-muted-foreground">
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
                  <Badge variant="outline">
                    {tr("tokens.requiredScope")}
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
                {tr("tokens.tryApi")}
              </Button>
            </div>

            {/* cURL */}
            <div className="space-y-2">
              <div className="flex items-center justify-between">
                <h3 className="text-xs font-semibold">
                  {tr("tokens.curlExample")}
                </h3>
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
                  {selected.id === "status"
                    ? tr("tokens.queryResponse")
                    : tr("tokens.acceptedResponse")}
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
                <h3 className="text-xs font-semibold">
                  {tr("tokens.requestFields")}
                </h3>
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
                      {tr("tokens.allExamplesRequire")}{" "}
                      <code>messages:send</code>
                      {tr("tokens.inBatchesSetTheseFieldsPer")}
                      {version === "v2"
                        ? tr("tokens.setTargetModeIfBothRoute")
                        : tr("tokens.specifyingChannelsSkipsRoutingByDefault")}
                    </p>
                    <p>
                      <strong className="text-foreground">
                        {tr("tokens.routeDelivery")}
                      </strong>{" "}
                      {tr("tokens.rulesSelectChannelsAndTemplates")}
                      {version === "v2" &&
                        tr("tokens.defaultsToRoutesWhenChannelsAre")}
                    </p>
                    <code className="block break-all">
                      {tr("tokens.contentAlertRouteKeyOps")}
                    </code>
                    <p>
                      <strong className="text-foreground">
                        {tr("tokens.directOnly")}
                      </strong>{" "}
                      {tr("tokens.requires")} <code>messages:send:direct</code>
                      {tr("tokens.copyAnIdFromTheAllowlist")}
                      {version === "v2" &&
                        tr("tokens.defaultsToDirectWhenOnlyChannels")}
                    </p>
                    <code className="block break-all">
                      {tr("tokens.contentAlertChannelIdsMyPhone")}
                    </code>
                    <p>
                      <strong className="text-foreground">
                        {tr("tokens.directAndRouted")}
                      </strong>{" "}
                      {tr("tokens.alsoRequires")}{" "}
                      <code>messages:send:routes-and-direct</code>
                      {tr("tokens.sendToAPhoneAndRoute")}
                    </p>
                    <code className="block break-all">
                      {version === "v2"
                        ? tr("tokens.contentAlertChannelIdsMyPhone2")
                        : tr("tokens.contentAlertChannelIdsMyPhone3")}
                    </code>
                  </div>
                )}

                {selected.id === "simple-get" && (
                  <div className="rounded-lg border border-amber-200 bg-amber-50/70 px-3.5 py-2.5 text-xs text-amber-800 dark:border-amber-500/25 dark:bg-amber-500/10 dark:text-amber-300">
                    {tr("tokens.getMessageContentAndQueryTokens")}
                  </div>
                )}
              </div>
            )}

            {/* Error codes */}
            <div className="space-y-2.5">
              <h3 className="text-xs font-semibold">
                {tr("tokens.commonErrorCodes")}
              </h3>
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                {errorCodes().map(([code, desc]) => (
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
          version={version}
          channels={channels}
          tokens={tokens}
          endpoint={debugEndpoint}
          onClose={() => setDebugEndpoint(null)}
        />
      )}
    </div>
  );
}
