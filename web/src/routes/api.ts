import { APIError } from "../stores/auth";

export interface Route {
  id?: string;
  name: string;
  priority: number;
  enabled: boolean;
  stop_on_match: boolean;
  match: Record<string, unknown>;
  targets: Array<Record<string, unknown>>;
  created_at?: string;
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

export const routeAPI = {
  list: (csrf: string) =>
    call<{ items: Route[]; revision: number }>("/routes", csrf),
  create: (csrf: string, input: Route) =>
    call<Route>("/routes", csrf, {
      method: "POST",
      body: JSON.stringify(input),
    }),
  update: (csrf: string, id: string, input: Route) =>
    call<Route>(`/routes/${id}`, csrf, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  remove: (csrf: string, id: string) =>
    call(`/routes/${id}`, csrf, { method: "DELETE", body: "{}" }),
  reorder: (csrf: string, ids: string[]) =>
    call("/routes/reorder", csrf, {
      method: "POST",
      body: JSON.stringify({ ids }),
    }),
  test: (csrf: string, message: Record<string, unknown>) =>
    call<Record<string, unknown>>("/routes/test-match", csrf, {
      method: "POST",
      body: JSON.stringify(message),
    }),
};
