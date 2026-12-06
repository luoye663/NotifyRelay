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

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  return apiRequest<T>(path, init);
}

export const digestAPI = {
  list: (status = "", signal?: AbortSignal) =>
    request<{ items: DigestBucket[] }>(
      `/digest-buckets${status ? `?status=${encodeURIComponent(status)}` : ""}`,
      signal ? { signal } : undefined,
    ),
  get: (id: string, signal?: AbortSignal) =>
    request<DigestBucket>(
      `/digest-buckets/${id}`,
      signal ? { signal } : undefined,
    ),
  action: (id: string, action: "close" | "retry") =>
    request<Record<string, boolean>>(`/digest-buckets/${id}/${action}`, {
      method: "POST",
      body: "{}",
    }),
  dashboard: () => request<DigestDashboard>("/dashboard/digests"),
};
import { apiRequest } from "../api/client";
