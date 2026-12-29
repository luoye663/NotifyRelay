import { tr, translatedOr, diagnosticText } from "@/i18n";
export interface Envelope<T> {
  data: T;
  request_id: string;
}

interface Issue {
  reason?: string;
  params?: Record<string, string>;
}
interface ErrorEnvelope {
  error?: Issue & {
    code?: string;
    message?: string;
    details?: Record<string, string>;
    field_errors?: Record<string, Issue>;
  };
  request_id?: string;
}

function issueText(issue: ErrorEnvelope["error"], code: string, raw: string) {
  const fallback =
    code === "UPDATE_CONFLICT" || code === "AGENT_UNAVAILABLE"
      ? diagnosticText(raw)
      : raw;
  const message = translatedOr("error." + code, fallback, issue?.params);
  return issue?.reason
    ? translatedOr("error." + issue.reason, message, issue.params)
    : message;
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
    readonly issue?: ErrorEnvelope["error"],
  ) {
    message = issueText(issue, code, message);
    super(requestID ? `${message} (Request ID: ${requestID})` : message);
    this.name = "APIError";
    this.code = code;
    this.requestID = requestID;
    this.status = status;
    this.details = details;
  }

  localizedMessage() {
    if (!this.issue?.message) return this.message;
    const message = issueText(this.issue, this.code, this.issue.message);
    return this.requestID
      ? message + " (Request ID: " + this.requestID + ")"
      : message;
  }

  get fieldErrors() {
    return Object.fromEntries(
      Object.entries(this.issue?.field_errors ?? {}).map(([field, issue]) => [
        field,
        translatedOr(
          "error." + issue.reason,
          this.details?.[field] ?? "",
          issue.params,
        ),
      ]),
    );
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
        tr("common.serverReturnedAnUnreadableResponse"),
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
        body.error?.message ?? tr("common.requestFailed"),
        body.request_id ?? "",
        body.error?.code,
        response.status,
        body.error?.details,
        body.error,
      );
    }
    return body.data;
  } catch (reason) {
    if (reason instanceof APIError) throw reason;
    if (controller.signal.aborted)
      throw new APIError(
        tr("common.requestCancelledOrTimedOut"),
        "",
        "REQUEST_ABORTED",
      );
    throw new APIError(
      tr("common.cannotConnectToNotifyrelay"),
      "",
      "NETWORK_ERROR",
    );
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
