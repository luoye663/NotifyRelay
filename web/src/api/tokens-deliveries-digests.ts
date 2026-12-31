import type { StatisticSample } from "./management";
import { tr } from "@/i18n";
import { apiRequest, toQuery } from "./client";

export type TokenScope =
  | "messages:send"
  | "messages:read:self"
  | "messages:send:direct"
  | "messages:send:routes-and-direct";

export const TOKEN_SCOPES: Array<{
  value: TokenScope;
  name: string;
  description: string;
}> = [
  {
    value: "messages:send",
    get name() {
      return tr("common.sendMessages");
    },
    get description() {
      return tr("common.routesSelectChannelsAndTemplatesBy");
    },
  },
  {
    value: "messages:read:self",
    get name() {
      return tr("common.queryMessageStatus");
    },
    get description() {
      return tr("common.onlyMessagesCreatedByThisToken");
    },
  },
  {
    value: "messages:send:direct",
    get name() {
      return tr("common.directDelivery");
    },
    get description() {
      return tr("common.allowCallersToSpecifyChannelsWith");
    },
  },
  {
    value: "messages:send:routes-and-direct",
    get name() {
      return tr("common.directDeliveryWithRouting");
    },
    get description() {
      return tr("common.allowCallersToAlsoApplyRoutes");
    },
  },
];

export function scopeName(scope: TokenScope) {
  return TOKEN_SCOPES.find((item) => item.value === scope)?.name ?? scope;
}

export interface APIToken {
  id: string;
  name: string;
  prefix: string;
  scopes: TokenScope[];
  allowed_channel_ids: string[];
  default_route_key: string;
  reject_if_no_route: boolean;
  rate_per_second: number;
  burst: number;
  enabled: boolean;
  revealable: boolean;
  expires_at: string | null;
  last_used_at: string | null;
  created_at: string;
  updated_at: string;
  revoked_at: string | null;
}

export interface TokenListResponse {
  items: APIToken[];
  vault_initialized: boolean;
  reveal_ttl_seconds: number;
}

export interface VaultUnlockResponse {
  grant_token: string;
  expires_at: string;
  expires_in_seconds: number;
}

export interface RevealedTokenResponse {
  id: string;
  prefix: string;
  token: string;
  expires_at: string;
}

export interface TokenInput {
  name: string;
  scopes: TokenScope[];
  allowed_channel_ids: string[];
  default_route_key: string;
  reject_if_no_route: boolean;
  rate_per_second: number;
  burst: number;
  enabled?: boolean;
  expires_at: string | null;
}

export const tokenAPI = {
  list: (signal?: AbortSignal) =>
    apiRequest<TokenListResponse>(
      "/api-tokens",
      signal ? { signal } : undefined,
    ),
  create: (input: TokenInput) =>
    apiRequest<APIToken & { token: string }>("/api-tokens", {
      method: "POST",
      body: JSON.stringify(input),
    }),
  update: (id: string, input: TokenInput) =>
    apiRequest<{ updated: boolean }>(`/api-tokens/${id}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  rotate: (id: string) =>
    apiRequest<{ token: string; revealable: boolean }>(
      `/api-tokens/${id}/rotate`,
      {
        method: "POST",
        body: "{}",
      },
    ),
  unlock: (password: string) =>
    apiRequest<VaultUnlockResponse>("/api-tokens/unlock", {
      method: "POST",
      body: JSON.stringify({ password }),
    }),
  lock: (grantToken?: string) =>
    apiRequest<{ locked: boolean }>("/api-tokens/lock", {
      method: "POST",
      ...(grantToken ? { headers: { "X-Token-Vault-Grant": grantToken } } : {}),
      body: "{}",
    }),
  reveal: (id: string, grantToken: string) =>
    apiRequest<RevealedTokenResponse>(`/api-tokens/${id}/reveal`, {
      method: "POST",
      headers: { "X-Token-Vault-Grant": grantToken },
      body: "{}",
    }),
  revoke: (id: string) =>
    apiRequest<{ revoked: boolean }>(`/api-tokens/${id}/revoke`, {
      method: "POST",
      body: "{}",
    }),
  remove: (id: string) =>
    apiRequest<{ deleted: boolean }>(`/api-tokens/${id}`, {
      method: "DELETE",
    }),
};

export interface Attempt {
  id: string;
  agent_id?: string;
  provider_duration_ms?: number;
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
  device_status?: "read" | "received" | "cancelled" | "expired" | "enqueued";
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

export const deliveryAPI = {
  list: (
    dead = false,
    filters: Record<string, string> = {},
    signal?: AbortSignal,
    silent = false,
  ) =>
    apiRequest<{ items: Delivery[]; next_cursor?: string }>(
      `${dead ? "/dead-letters" : "/deliveries"}${toQuery({ ...filters, limit: 20 })}`,
      {
        ...(signal ? { signal } : {}),
        silent,
      },
    ),
  get: (id: string, signal?: AbortSignal, silent = false) =>
    apiRequest<Delivery>(`/deliveries/${encodeURIComponent(id)}`, {
      ...(signal ? { signal } : {}),
      silent,
    }),
  action: (id: string, action: "retry-now" | "replay" | "cancel") =>
    apiRequest<{ delivery_id?: string }>(`/deliveries/${id}/${action}`, {
      method: "POST",
      body: "{}",
    }),
  batch: (ids: string[], action: "replay" | "cancel") =>
    apiRequest<{ delivery_ids: string[]; count: number }>(
      `/dead-letters/${action}-batch`,
      {
        method: "POST",
        body: JSON.stringify({ ids }),
      },
    ),
};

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

export interface DigestDashboard extends StatisticSample {
  raw_item_count: number;
  output_deliveries: number;
  compression_ratio: number;
}

export const digestAPI = {
  list: (status = "", signal?: AbortSignal, silent = false) =>
    apiRequest<{ items: DigestBucket[] }>(
      `/digest-buckets${status ? `?status=${encodeURIComponent(status)}` : ""}`,
      { signal, silent },
    ),
  get: (id: string, signal?: AbortSignal, silent = false) =>
    apiRequest<DigestBucket>(`/digest-buckets/${encodeURIComponent(id)}`, {
      signal,
      silent,
    }),
  action: (id: string, action: "close" | "retry") =>
    apiRequest<Record<string, boolean>>(`/digest-buckets/${id}/${action}`, {
      method: "POST",
      body: "{}",
    }),
  dashboard: (signal?: AbortSignal, silent = false) =>
    apiRequest<DigestDashboard>("/dashboard/digests", { signal, silent }),
};
