export interface Attempt {
  id: string;
  attempt_no: number;
  started_at: string;
  finished_at?: string;
  duration_ms?: number;
  outcome: string;
  retryable?: boolean;
  retry_after_ms?: number;
  http_status?: number;
  provider_code?: string;
  provider_message_id?: string;
  error_message?: string;
}

export interface Delivery {
  id: string;
  message_id: string;
  channel_id: string;
  channel_name: string;
  provider_type: string;
  kind: string;
  status: string;
  replay_of_delivery_id?: string;
  attempt_count: number;
  max_attempts: number;
  available_at: string;
  completed_at?: string;
  last_error_code?: string;
  last_error_message?: string;
  last_http_status?: number;
  attempts?: Attempt[];
}

interface Envelope<T> {
  data: T;
  error?: { message?: string };
}

function csrfFromCookie() {
  const item = document.cookie
    .split("; ")
    .find((value) => value.startsWith("notifyrelay_csrf="));
  return item ? decodeURIComponent(item.slice("notifyrelay_csrf=".length)) : "";
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(`/api/admin/v1${path}`, {
    credentials: "same-origin",
    ...init,
    headers: {
      "Content-Type": "application/json",
      ...(init?.method ? { "X-CSRF-Token": csrfFromCookie() } : {}),
      ...init?.headers,
    },
  });
  const body = (await response.json()) as Envelope<T>;
  if (!response.ok) throw new Error(body.error?.message ?? "投递请求失败");
  return body.data;
}

export const deliveryAPI = {
  list: (dead = false) =>
    request<{ items: Delivery[] }>(dead ? "/dead-letters" : "/deliveries"),
  get: (id: string) => request<Delivery>(`/deliveries/${id}`),
  action: (id: string, action: "retry-now" | "replay" | "cancel") =>
    request<Record<string, unknown>>(`/deliveries/${id}/${action}`, {
      method: "POST",
      body: "{}",
    }),
  batch: (ids: string[], action: "replay" | "cancel") =>
    request<Record<string, unknown>>(`/dead-letters/${action}-batch`, {
      method: "POST",
      body: JSON.stringify({ ids }),
    }),
};
