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

export interface ChannelQueueSummary {
  pending_retry_count: number;
  processing_count: number;
  test_pending_count: number;
}

export interface DisableResult {
  updated: boolean;
  pending_policy: "cancel" | "retain";
  cancelled_count: number;
  retained_count: number;
  processing_count: number;
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  return apiRequest<T>(`/channels${path}`, init);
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

export function channelQueueSummary(id: string, signal?: AbortSignal) {
  return request<ChannelQueueSummary>(
    `/${id}/queue-summary`,
    signal ? { signal } : undefined,
  );
}

export function disableChannel(id: string, pendingPolicy: "cancel" | "retain") {
  return request<DisableResult>(`/${id}/disable`, {
    method: "POST",
    body: JSON.stringify({ pending_policy: pendingPolicy }),
  });
}
import { apiRequest } from "../api/client";
