export interface SecretState {
  is_set: boolean;
  masked: string;
}

export interface Channel {
  id: string;
  name: string;
  provider_type: string;
  provider_schema_version: number;
  enabled: boolean;
  config: Record<string, unknown>;
  config_version: number;
  rate_per_second: number;
  burst: number;
  max_concurrency: number;
  timeout_ms: number;
  max_attempts: number;
  health: { status: "unknown" | "healthy" | "degraded" | "error" };
  secrets: Record<string, SecretState>;
  created_at: string;
  updated_at: string;
  archived_at: string | null;
}

interface Envelope<T> {
  data: T;
  request_id: string;
  error?: { message?: string; details?: Record<string, string> };
}

function csrfFromCookie() {
  const prefix = "notifyrelay_csrf=";
  const item = document.cookie
    .split("; ")
    .find((value) => value.startsWith(prefix));
  return item ? decodeURIComponent(item.slice(prefix.length)) : "";
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(`/api/admin/v1/channels${path}`, {
    credentials: "same-origin",
    ...init,
    headers: {
      "Content-Type": "application/json",
      ...(init?.method && init.method !== "GET"
        ? { "X-CSRF-Token": csrfFromCookie() }
        : {}),
      ...init?.headers,
    },
  });
  const body = (await response.json()) as Envelope<T>;
  if (!response.ok) throw new Error(body.error?.message ?? "通道请求失败");
  return body.data;
}

export function listChannels() {
  return request<{ items: Channel[] }>("").then((result) => result.items);
}
export function createChannel(input: Record<string, unknown>) {
  return request<Channel>("", {
    method: "POST",
    body: JSON.stringify(input),
  });
}
export function updateChannel(id: string, input: Record<string, unknown>) {
  return request<Channel>(`/${id}`, {
    method: "PUT",
    body: JSON.stringify(input),
  });
}
export function channelAction(
  id: string,
  action: "enable" | "disable" | "archive" | "clone" | "test",
) {
  return request<Record<string, unknown>>(`/${id}/${action}`, {
    method: "POST",
    body: "{}",
  });
}
