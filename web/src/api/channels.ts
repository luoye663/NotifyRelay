import { apiRequest } from "./client";

export interface SecretState {
  is_set: boolean;
  masked: string;
}

export interface ChannelHealth {
  status: "unknown" | "healthy" | "degraded" | "error";
  consecutive_failures?: number;
  blocked_until?: string;
  last_test_at?: string;
  last_success_at?: string;
  last_error_at?: string;
  last_error_code?: string;
  last_error_message?: string;
}

export interface Channel {
  agent_groups?: string[];
  id: string;
  short_id: string;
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
  health: ChannelHealth;
  secrets: Record<string, SecretState>;
  created_at: string;
  updated_at: string;
  archived_at: string | null;
}

export type ChannelSummary = Pick<
  Channel,
  "id" | "short_id" | "name" | "provider_type" | "enabled" | "archived_at"
>;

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

export const channelAPI = {
  listSummaries: (signal?: AbortSignal) =>
    apiRequest<{ items: ChannelSummary[] }>(
      "/channels?view=summary",
      signal ? { signal } : undefined,
    ).then((r) => r.items),
  list: (signal?: AbortSignal) =>
    apiRequest<{ items: Channel[] }>(
      "/channels",
      signal ? { signal } : undefined,
    ).then((r) => r.items),
  create: (input: Record<string, unknown>) =>
    apiRequest<Channel>("/channels", {
      method: "POST",
      body: JSON.stringify(input),
    }),
  update: (id: string, input: Record<string, unknown>) =>
    apiRequest<Channel>(`/channels/${id}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  action: (
    id: string,
    action: "enable" | "disable" | "archive" | "clone" | "test",
  ) =>
    apiRequest<Record<string, unknown>>(`/channels/${id}/${action}`, {
      method: "POST",
      body: "{}",
    }),
  health: (id: string, signal?: AbortSignal) =>
    apiRequest<ChannelHealth>(`/channels/${encodeURIComponent(id)}/health`, {
      signal,
    }),
  queueSummary: (id: string, signal?: AbortSignal) =>
    apiRequest<ChannelQueueSummary>(
      `/channels/${id}/queue-summary`,
      signal ? { signal } : undefined,
    ),
  disable: (id: string, pendingPolicy: "cancel" | "retain") =>
    apiRequest<DisableResult>(`/channels/${id}/disable`, {
      method: "POST",
      body: JSON.stringify({ pending_policy: pendingPolicy }),
    }),
};

export interface ConnectionEvent {
  at: number;
  transport: string;
  stage: string;
  result: string;
  duration_ms: number;
  trace: string;
  verified: boolean;
}

export interface DeviceStatus {
  agent_id?: string;
  distributed?: boolean;
  last_connected?: number;
  last_offline?: number;
  last_transport?: "tcp" | "wss";
  events?: ConnectionEvent[];
  channel_enabled?: boolean;
  enabled: boolean;
  paired: boolean;
  online: boolean;
  name: string;
  os: string;
  version: string;
  network: string;
  heartbeat_seconds: number;
  last_activity: number;
  pending: number;
  pair_until: number;
  tls_version?: string;
  transport?: "tcp" | "wss";
  transport_switches?: number;
  inner_tls?: boolean;
}
export interface Pairing {
  version: 2 | 3 | 4;
  master_url?: string;
  server_spki_sha256?: string;
  address?: string;
  mode?: "tcp" | "wss" | "auto";
  wss_url?: string;
  inner_tls?: boolean;
  max_heartbeat?: number;
  device_id: string;
  secret: string;
  expires_at: number;
}
export interface RouteUpdate {
  version: 3;
  kind: "routes";
  payload: string;
  mac: string;
  expires_at: number;
}
export interface DeviceRow extends DeviceStatus {
  channel_id: string;
  channel_name: string;
  channel_enabled: boolean;
}
export interface DeviceList {
  items: DeviceRow[];
  tcp_listening: boolean;
  ws_listening: boolean;
}

export const deviceAPI = {
  list: (signal?: AbortSignal) =>
    apiRequest<DeviceList>("/devices", { signal, silent: true }),
  routes: (id: string, token: string) =>
    apiRequest<RouteUpdate>(`/channels/${id}/device/routes`, {
      method: "POST",
      headers: { "X-Reauth-Token": token },
    }),
  status: (id: string, signal?: AbortSignal) =>
    apiRequest<DeviceStatus>(`/channels/${id}/device`, {
      silent: true,
      signal,
    }),
  pair: (id: string, token: string) =>
    apiRequest<Pairing>(`/channels/${id}/device/pair`, {
      method: "POST",
      headers: { "X-Reauth-Token": token },
    }),
  action: (
    id: string,
    action: "cancel" | "disconnect" | "revoke",
    token?: string,
  ) =>
    apiRequest<{ updated: boolean }>(`/channels/${id}/device/${action}`, {
      method: "POST",
      headers: token ? { "X-Reauth-Token": token } : {},
    }),
};
