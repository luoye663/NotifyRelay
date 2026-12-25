import { apiRequest, toQuery } from "./client";

export interface Page<T> {
  items: T[];
  next_cursor?: string;
}

export interface MessageItem {
  token_name: string;
  caller_ip: string;
  id: string;
  request_id: string;
  source: string;
  group_key?: string;
  route_key: string;
  title: string;
  content: string;
  content_format: string;
  level: string;
  status: string;
  tags: string[];
  metadata: Record<string, unknown>;
  matched_rules: unknown[];
  created_at: string;
  updated_at: string;
  deliveries?: Array<Record<string, unknown>>;
  digest_targets?: Array<Record<string, unknown>>;
}

export interface DashboardData {
  ingest: { "1h": number; "24h": number };
  deliveries: Record<string, number>;
  pending: number;
  oldest_pending_at?: string;
  channels: Array<Record<string, unknown>>;
  database_bytes: number;
  wal_bytes: number;
  disk_free_bytes: number;
  storage_protected: boolean;
  storage_protection_reason?: string;
  warnings: Array<Record<string, unknown>>;
  effective_settings?: Record<string, number>;
}

export type RuntimeRange = "1h" | "6h" | "24h" | "7d";

export interface RuntimeMetricSample {
  sampled_at: string;
  memory_rss_bytes: number;
  memory_heap_bytes: number;
  cpu_percent: number;
  gc_cycles: number;
  gc_pause_ns: number;
}

export interface RuntimeDashboardData {
  current?: RuntimeMetricSample;
  samples: RuntimeMetricSample[];
  sample_interval_seconds: number;
  retention_hours: number;
}

export interface RetryStatusRange {
  from: number;
  to: number;
}

export interface RetryPolicy {
  backoff_seconds: number[];
  jitter_percent: number;
  retry_network_errors: boolean;
  retry_timeouts: boolean;
  retry_response_read_errors: boolean;
  retry_http_status_ranges: RetryStatusRange[];
  respect_retry_after: boolean;
  max_retry_after_seconds: number;
  circuit_breaker_enabled: boolean;
  circuit_failure_threshold: number;
  circuit_block_seconds: number[];
}

export interface SettingsData {
  push_enabled: boolean;
  push_transport_mode: "tcp" | "wss" | "auto";
  push_wss_url: string;
  push_wss_inner_tls: boolean;
  push_wss_max_heartbeat: number;
  push_ws_bind: string;
  push_tcp_listening: boolean;
  push_ws_listening: boolean;
  push_public_addr: string;
  push_bind: string;
  push_listening: boolean;
  push_server_spki_sha256?: string;
  push_certificate_expires_at?: number;
  completed_days: number;
  dead_days: number;
  audit_days: number;
  runtime_sample_interval_seconds: number;
  runtime_history_retention_hours: number;
  max_pending_deliveries: number;
  max_open_digest_buckets: number;
  max_database_bytes: number;
  min_free_disk_bytes: number;
  min_free_disk_percent: number;
  timezone: string;
  allow_private_webhook_targets: boolean;
  use_outbound_proxy: boolean;
  outbound_proxy_configured: boolean;
  outbound_proxy_url?: string;
  turnstile_enabled: boolean;
  turnstile_site_key?: string;
  turnstile_secret_key?: string;
  turnstile_secret_configured: boolean;
  turnstile_clear_secret?: boolean;
  token_reveal_ttl_seconds: number;
  effective: string[];
  restart_required: string[];
  retry_policy: RetryPolicy;
}

export interface BackupItem {
  name: string;
  size_bytes: number;
  created_at: string;
}

export interface AuditItem {
  id: string;
  actor_type: string;
  actor_id?: string;
  action: string;
  resource_type: string;
  resource_id?: string;
  request_id?: string;
  summary: unknown;
  created_at: string;
}

export const managementAPI = {
  dashboard: (signal?: AbortSignal, silent = false) =>
    apiRequest<DashboardData>("/dashboard", {
      ...(signal ? { signal } : {}),
      silent,
    }),
  runtimeDashboard: (
    range: RuntimeRange,
    signal?: AbortSignal,
    silent = false,
  ) =>
    apiRequest<RuntimeDashboardData>(
      `/dashboard/runtime${toQuery({ range })}`,
      {
        ...(signal ? { signal } : {}),
        silent,
      },
    ),
  messages: (
    filters: Record<string, string>,
    signal?: AbortSignal,
    silent = false,
  ) =>
    apiRequest<Page<MessageItem>>(
      `/messages${toQuery({ ...filters, limit: 20 })}`,
      {
        ...(signal ? { signal } : {}),
        silent,
      },
    ),
  message: (id: string, signal?: AbortSignal) =>
    apiRequest<MessageItem>(
      `/messages/${encodeURIComponent(id)}`,
      signal ? { signal } : {},
    ),
  cancelMessage: (id: string) =>
    apiRequest(`/messages/${encodeURIComponent(id)}/cancel`, {
      method: "POST",
      body: "{}",
    }),
  audit: (filters: Record<string, string>, signal?: AbortSignal) =>
    apiRequest<Page<AuditItem>>(
      `/audit-logs${toQuery({ ...filters, limit: 20 })}`,
      signal ? { signal } : {},
    ),
  settings: (signal?: AbortSignal) =>
    apiRequest<SettingsData>("/settings", signal ? { signal } : undefined),
  updateSettings: (
    value: SettingsData & { confirm_wss_proxy_access?: boolean },
  ) =>
    apiRequest<SettingsData>("/settings", {
      method: "PUT",
      body: JSON.stringify(value),
    }),
  reauth: (password: string) =>
    apiRequest<{ token: string; expires_in_seconds: number }>("/auth/re-auth", {
      method: "POST",
      body: JSON.stringify({ password }),
    }),
  maintenance: (action: "checkpoint" | "integrity-check", token: string) =>
    apiRequest<Record<string, unknown>>(`/maintenance/${action}`, {
      method: "POST",
      headers: { "X-Reauth-Token": token },
      body: "{}",
    }),
  backups: (signal?: AbortSignal) =>
    apiRequest<{ items: BackupItem[] }>(
      "/backups",
      signal ? { signal } : undefined,
    ),
  createBackup: (token: string) =>
    apiRequest<BackupItem>("/backups", {
      method: "POST",
      headers: { "X-Reauth-Token": token },
      body: "{}",
    }),
};
