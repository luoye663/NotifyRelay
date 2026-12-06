import { apiRequest } from "../api/client";

export interface Route {
  id?: string;
  name: string;
  priority: number;
  enabled: boolean;
  stop_on_match: boolean;
  match: RouteMatch;
  targets: RouteTarget[] | null;
  created_at?: string;
}

export interface RouteCondition {
  field: string;
  op: string;
  value?: string | string[];
}

export interface RouteMatch {
  all?: RouteCondition[];
  any?: RouteCondition[];
  none?: RouteCondition[];
}

export interface RouteTarget {
  id?: string;
  channel_id: string;
  template_id: string;
  enabled: boolean;
  delivery_mode: "immediate" | "digest";
  delivery_priority: number;
  aggregate_window_ms?: number;
  aggregate_key_template?: string;
  aggregate_max_items?: number;
  aggregate_overflow?: "count_only" | "drop_oldest_sample";
  max_attempts_override?: number;
}

export interface RoutePreview {
  rules: Array<{
    rule_id: string;
    name: string;
    matched: boolean;
    conditions: Array<{ field: string; op: string; matched: boolean }>;
  }>;
  matched_ids: string[];
  targets: RouteTarget[] | null;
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
  preview: (
    csrf: string,
    rule: Route,
    message: Record<string, unknown>,
    signal?: AbortSignal,
  ) =>
    call<RoutePreview>("/routes/preview", csrf, {
      method: "POST",
      body: JSON.stringify({ rule, message }),
      ...(signal ? { signal } : {}),
    }),
};
