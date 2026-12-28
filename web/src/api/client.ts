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
  readonly details?: Record<string, string>;

  constructor(
    message: string,
    requestID = "",
    code = "REQUEST_FAILED",
    status = 0,
    details?: Record<string, string>,
  ) {
    super(requestID ? `${message} (Request ID: ${requestID})` : message);
    this.name = "APIError";
    this.code = code;
    this.requestID = requestID;
    this.status = status;
    this.details = details;
  }
}

let unauthorizedHandler: (() => void) | undefined;
let pendingRequestCount = 0;
const pendingListeners = new Set<() => void>();

function notifyPendingListeners() {
  for (const listener of pendingListeners) {
    listener();
  }
}

export function getPendingRequestCount() {
  return pendingRequestCount;
}

export function subscribePendingRequests(listener: () => void) {
  pendingListeners.add(listener);
  return () => {
    pendingListeners.delete(listener);
  };
}

export function onUnauthorized(handler?: () => void) {
  unauthorizedHandler = handler;
}

export interface APIRequestInit extends RequestInit {
  /** Skip incrementing the global loading indicator (for silent background polling/SSE refreshes). */
  silent?: boolean;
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
  init: APIRequestInit = {},
  timeoutMS = 15000,
): Promise<T> {
  const { silent = false, ...fetchInit } = init;
  const method = (fetchInit.method ?? "GET").toUpperCase();
  const trackLoading = !silent && (method === "GET" || method === "HEAD");
  if (trackLoading) {
    pendingRequestCount += 1;
    notifyPendingListeners();
  }
  const controller = new AbortController();
  const timer = globalThis.setTimeout(
    () =>
      controller.abort(new DOMException("Request timed out", "TimeoutError")),
    timeoutMS,
  );
  const abort = () => controller.abort(fetchInit.signal?.reason);
  fetchInit.signal?.addEventListener("abort", abort, { once: true });
  try {
    const response = await fetch(`/api/admin/v1${path}`, {
      ...fetchInit,
      credentials: "same-origin",
      signal: controller.signal,
      headers: {
        Accept: "application/json",
        ...(fetchInit.body ? { "Content-Type": "application/json" } : {}),
        ...(method !== "GET" && method !== "HEAD"
          ? { "X-CSRF-Token": csrfFromCookie() }
          : {}),
        ...fetchInit.headers,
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
      if (
        response.status === 401 &&
        (!body.error?.code || body.error.code === "UNAUTHORIZED")
      ) {
        unauthorizedHandler?.();
      }
      throw new APIError(
        body.error?.message ?? "请求失败",
        body.request_id ?? "",
        body.error?.code,
        response.status,
        body.error?.details,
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
    fetchInit.signal?.removeEventListener("abort", abort);
    if (trackLoading) {
      pendingRequestCount = Math.max(0, pendingRequestCount - 1);
      notifyPendingListeners();
    }
  }
}

export function toQuery(values: Record<string, string | number | undefined>) {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(values)) {
    if (value !== "" && value !== undefined) query.set(key, String(value));
  }
  return query.size ? `?${query}` : "";
}
