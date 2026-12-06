import { apiRequest } from "../api/client";

export type TokenScope =
  | "messages:send"
  | "messages:read:self"
  | "messages:send:direct"
  | "messages:send:routes-and-direct";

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
  expires_at: string | null;
  last_used_at: string | null;
  created_at: string;
  updated_at: string;
  revoked_at: string | null;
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
  list: () => apiRequest<{ items: APIToken[] }>("/api-tokens"),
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
    apiRequest<{ token: string }>(`/api-tokens/${id}/rotate`, {
      method: "POST",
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
