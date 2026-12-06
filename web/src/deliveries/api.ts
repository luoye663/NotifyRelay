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
  retry_policy_id: string;
  available_at: string;
  first_attempt_at?: string;
  completed_at?: string;
  created_at: string;
  updated_at: string;
  last_error_code?: string;
  last_error_message?: string;
  last_http_status?: number;
  attempts?: Attempt[];
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  return apiRequest<T>(path, init);
}

export const deliveryAPI = {
  list: (
    dead = false,
    filters: Record<string, string> = {},
    signal?: AbortSignal,
  ) =>
    request<{ items: Delivery[]; next_cursor?: string }>(
      `${dead ? "/dead-letters" : "/deliveries"}${toQuery({ ...filters, limit: 20 })}`,
      signal ? { signal } : undefined,
    ),
  get: (id: string, signal?: AbortSignal) =>
    request<Delivery>(`/deliveries/${id}`, signal ? { signal } : undefined),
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
import { apiRequest, toQuery } from "../api/client";
