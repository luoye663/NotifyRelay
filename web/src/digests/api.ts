export interface DigestSample {
  id: string;
  title: string;
  content: string;
  level: string;
  source: string;
  scheduled_at: string;
}

export interface DigestBucket {
  id: string;
  route_target_id: string;
  channel_id: string;
  channel_name: string;
  template_id: string;
  aggregation_key: string;
  status: string;
  last_error?: string;
  output_message_id?: string;
  output_delivery_id?: string;
  window_start: string;
  window_end: string;
  item_count: number;
  stored_count: number;
  dropped_count: number;
  max_items: number;
  items?: DigestSample[];
}

export interface DigestDashboard {
  raw_item_count: number;
  output_deliveries: number;
  compression_ratio: number;
}

interface Envelope<T> {
  data: T;
  request_id?: string;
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
  if (!response.ok) {
    const suffix = body.request_id ? ` (${body.request_id})` : "";
    throw new Error(`${body.error?.message ?? "摘要请求失败"}${suffix}`);
  }
  return body.data;
}

export const digestAPI = {
  list: (status = "") =>
    request<{ items: DigestBucket[] }>(
      `/digest-buckets${status ? `?status=${encodeURIComponent(status)}` : ""}`,
    ),
  get: (id: string) => request<DigestBucket>(`/digest-buckets/${id}`),
  action: (id: string, action: "close" | "retry") =>
    request<Record<string, boolean>>(`/digest-buckets/${id}/${action}`, {
      method: "POST",
      body: "{}",
    }),
  dashboard: () => request<DigestDashboard>("/dashboard/digests"),
};
