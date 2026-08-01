import { apiRequest } from "../api/client";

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
  void csrf;
  return apiRequest<T>(path, init);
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
