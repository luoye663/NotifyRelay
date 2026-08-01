import { apiRequest, toQuery } from "./client";

export interface Page<T> {
  items: T[];
  next_cursor?: string;
}
export interface MessageItem {
  id: string;
  request_id: string;
  source: string;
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
  warnings: Array<Record<string, unknown>>;
}
export interface SettingsData {
  retention_days: number;
  backlog_warning_threshold: number;
  timezone: string;
  allow_private_webhook_targets: boolean;
  outbound_proxy_configured: boolean;
  outbound_proxy_url?: string;
  clear_outbound_proxy?: boolean;
  effective: string[];
  restart_required: string[];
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
  dashboard: () => apiRequest<DashboardData>("/dashboard"),
  messages: (filters: Record<string, string>) =>
    apiRequest<Page<MessageItem>>(`/messages${toQuery(filters)}`),
  message: (id: string) =>
    apiRequest<MessageItem>(`/messages/${encodeURIComponent(id)}`),
  cancelMessage: (id: string) =>
    apiRequest(`/messages/${encodeURIComponent(id)}/cancel`, {
      method: "POST",
      body: "{}",
    }),
  audit: (filters: Record<string, string>) =>
    apiRequest<Page<AuditItem>>(`/audit-logs${toQuery(filters)}`),
  settings: () => apiRequest<SettingsData>("/settings"),
  updateSettings: (value: SettingsData) =>
    apiRequest<SettingsData>("/settings", {
      method: "PUT",
      body: JSON.stringify(value),
    }),
};
