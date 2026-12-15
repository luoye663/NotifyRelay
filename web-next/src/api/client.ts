export interface Envelope<T> {
  data: T;
  request_id: string;
}

interface ErrorEnvelope {
  error?: { code?: string; message?: string; details?: Record<string, string> };
  request_id?: string;
}

export class APIError extends Error {
  readonly code: string;
  readonly requestID: string;
  readonly status: number;

  constructor(
    message: string,
    requestID = "",
    code = "REQUEST_FAILED",
    status = 0,
  ) {
    super(requestID ? `${message} (Request ID: ${requestID})` : message);
    this.name = "APIError";
    this.code = code;
    this.requestID = requestID;
    this.status = status;
  }
}

let unauthorizedHandler: (() => void) | undefined;

export function onUnauthorized(handler?: () => void) {
  unauthorizedHandler = handler;
}

function csrfFromCookie() {
  const prefix = "notifyrelay_csrf=";
  const item = document.cookie
    .split("; ")
    .find((value) => value.startsWith(prefix));
  return item ? decodeURIComponent(item.slice(prefix.length)) : "";
}

export async function apiRequest<T>(
  path: string,
  init: RequestInit = {},
  timeoutMS = 15000,
): Promise<T> {
  const controller = new AbortController();
  const timer = globalThis.setTimeout(
    () =>
      controller.abort(new DOMException("Request timed out", "TimeoutError")),
    timeoutMS,
  );
  const abort = () => controller.abort(init.signal?.reason);
  init.signal?.addEventListener("abort", abort, { once: true });
  try {
    const method = (init.method ?? "GET").toUpperCase();
    const response = await fetch(`/api/admin/v1${path}`, {
      ...init,
      credentials: "same-origin",
      signal: controller.signal,
      headers: {
        Accept: "application/json",
        ...(init.body ? { "Content-Type": "application/json" } : {}),
        ...(method !== "GET" && method !== "HEAD"
          ? { "X-CSRF-Token": csrfFromCookie() }
          : {}),
        ...init.headers,
      },
    });
    let body: (Envelope<T> & ErrorEnvelope) | undefined;
    try {
      body = (await response.json()) as Envelope<T> & ErrorEnvelope;
    } catch {
      throw new APIError(
        "服务器返回了无法解析的响应",
        response.headers.get("X-Request-ID") ?? "",
        "INVALID_RESPONSE",
        response.status,
      );
    }
    if (!response.ok) {
      if (response.status === 401) unauthorizedHandler?.();
      throw new APIError(
        body.error?.message ?? "请求失败",
        body.request_id ?? "",
        body.error?.code,
        response.status,
      );
    }
    return body.data;
  } catch (reason) {
    if (reason instanceof APIError) throw reason;
    if (controller.signal.aborted)
      throw new APIError("请求已取消或超时", "", "REQUEST_ABORTED");
    throw new APIError("无法连接到 NotifyRelay", "", "NETWORK_ERROR");
  } finally {
    globalThis.clearTimeout(timer);
    init.signal?.removeEventListener("abort", abort);
  }
}

export function toQuery(values: Record<string, string | number | undefined>) {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(values)) {
    if (value !== "" && value !== undefined) query.set(key, String(value));
  }
  return query.size ? `?${query}` : "";
}
