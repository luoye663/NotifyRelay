import { APIError } from "../stores/auth";

export interface APIToken {
  id: string;
  name: string;
  prefix: string;
  scopes: string[];
  allowed_channel_ids: string[];
  default_route_key: string;
  reject_if_no_route: boolean;
  rate_per_second: number;
  burst: number;
  enabled: boolean;
  expires_at: string | null;
  last_used_at: string | null;
  revoked_at: string | null;
  token?: string;
}

export interface TokenInput {
  name: string;
  scopes: string[];
  allowed_channel_ids: string[];
  default_route_key: string;
  reject_if_no_route: boolean;
  rate_per_second: number;
  burst: number;
  enabled?: boolean;
  expires_at: string | null;
}

async function call<T>(path: string, csrf: string, init?: RequestInit) {
  const response = await fetch(`/api/admin/v1${path}`, {
    credentials: "same-origin",
    ...init,
    headers: {
      "Content-Type": "application/json",
      ...(init?.method ? { "X-CSRF-Token": csrf } : {}),
    },
  });
  const body = (await response.json()) as {
    data?: T;
    error?: { message?: string };
    request_id?: string;
  };
  if (!response.ok)
    throw new APIError(
      body.error?.message ?? "请求失败",
      body.request_id ?? "",
    );
  return body.data as T;
}

export const tokenAPI = {
  list: (csrf: string) => call<{ items: APIToken[] }>("/api-tokens", csrf),
  create: (csrf: string, input: TokenInput) =>
    call<APIToken>("/api-tokens", csrf, {
      method: "POST",
      body: JSON.stringify(input),
    }),
  update: (csrf: string, id: string, input: TokenInput) =>
    call<{ updated: boolean }>(`/api-tokens/${id}`, csrf, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  rotate: (csrf: string, id: string) =>
    call<{ token: string }>(`/api-tokens/${id}/rotate`, csrf, {
      method: "POST",
      body: "{}",
    }),
  revoke: (csrf: string, id: string) =>
    call<{ revoked: boolean }>(`/api-tokens/${id}/revoke`, csrf, {
      method: "POST",
      body: "{}",
    }),
};
