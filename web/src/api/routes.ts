import { apiRequest } from "./client";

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
  unavailable_reason?: string;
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

export type CanvasPoint = { x: number; y: number };

export interface RouteSet {
  layout?: {
    rules: (CanvasPoint | null)[];
    channel_nodes: Record<string, CanvasPoint & { channel_id: string }>;
    target_nodes: string[][];
  };
  items: Route[];
  version: string;
  deleted_ids?: string[];
}

export interface RuleTrace {
  status: "matched" | "missed" | "disabled" | "skipped";
  conditions?: RoutePreview["rules"][number]["conditions"];
  targets?: Array<{ status: string; first_rule?: number }>;
  stop?: boolean;
  stopped_by?: number;
}

export interface RouteTrace {
  rules: RuleTrace[];
  targets: RouteTarget[];
}

export interface RouteComparison {
  current: RouteTrace;
  draft: RouteTrace;
}

export const routeAPI = {
  previewSet: (
    set: RouteSet,
    message: Record<string, unknown>,
    signal: AbortSignal,
  ) =>
    apiRequest<RouteComparison>("/routes/preview-set", {
      method: "POST",
      body: JSON.stringify({ ...set, message }),
      signal,
    }),
  apply: (set: RouteSet) =>
    apiRequest<RouteSet>("/routes/apply", {
      method: "POST",
      body: JSON.stringify(set),
    }),
  list: (signal?: AbortSignal) =>
    apiRequest<RouteSet & { revision: number }>(
      "/routes",
      signal ? { signal } : undefined,
    ),
  create: (input: Route) =>
    apiRequest<Route>("/routes", {
      method: "POST",
      body: JSON.stringify(input),
    }),
  update: (id: string, input: Route) =>
    apiRequest<Route>(`/routes/${id}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  remove: (id: string) =>
    apiRequest(`/routes/${id}`, { method: "DELETE", body: "{}" }),
  reorder: (ids: string[]) =>
    apiRequest("/routes/reorder", {
      method: "POST",
      body: JSON.stringify({ ids }),
    }),
  testMatch: (message: Record<string, unknown>, signal?: AbortSignal) =>
    apiRequest<RoutePreview>("/routes/test-match", {
      method: "POST",
      body: JSON.stringify(message),
      signal,
    }),
  preview: (
    rule: Route,
    message: Record<string, unknown>,
    signal?: AbortSignal,
  ) =>
    apiRequest<RoutePreview>("/routes/preview", {
      method: "POST",
      body: JSON.stringify({ rule, message }),
      ...(signal ? { signal } : {}),
    }),
};
