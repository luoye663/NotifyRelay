import { apiRequest } from "./client";

export interface AgentGroup {
  id: string;
  name: string;
  proxy: string;
  backlog?: number;
  strategy?: "capacity" | "latency";
}
export interface Agent extends AgentGroup {
  node_type?: "embedded" | "standalone";
  enabled?: boolean;
  group_id: string;
  priority: number;
  capacity: number;
  delivery: boolean;
  push: boolean;
  draining: boolean;
  address: string;
  wss_url: string;
  agent_wss_inner_tls?: boolean | null;
  push_wss_inner_tls?: boolean | null;
}
export interface AgentStatus extends Agent {
  update?: import("./updates").UpdateStatus;
  effective_agent_wss_inner_tls?: boolean;
  effective_push_wss_inner_tls?: boolean;
  transport?: "unix" | "wss" | "embedded";
  batching?: boolean;
  batch_frames?: number;
  average_batch_size?: number;
  tls_version?: string;
  cached_channels?: number;
  registered: boolean;
  online: boolean;
  version: string;
  inflight: number;
  rtt_ms: number;
  error?: string;
  server_spki_sha256?: string;
  attempts: number;
  success: number;
  devices: number;
}
export interface Fleet {
  agent_wss_inner_tls?: boolean;
  push_wss_inner_tls?: boolean;
  master_fingerprint?: string;
  groups: AgentGroup[];
  nodes: AgentStatus[];
}
export const agentAPI = {
  list: (signal?: AbortSignal) =>
    apiRequest<Fleet>("/agents", { silent: true, signal }),
  performance: (channel: string, signal?: AbortSignal) =>
    apiRequest<AgentPerformance>(
      `/agents/performance?channel_id=${encodeURIComponent(channel)}`,
      { silent: true, signal },
    ),
  change: (
    action: string,
    id: string,
    model?: AgentGroup,
    confirmed?: boolean,
  ) =>
    apiRequest<{ id: string; code?: string; expires_at?: number }>("/agents", {
      method: "POST",
      body: JSON.stringify({
        action,
        id,
        [action === "embedded" ? "node" : action]: model,
        confirm_wss_proxy_access: confirmed,
      }),
    }),
};

export interface AgentPerformance {
  channel_id: string;
  group_id: string;
  strategy: "capacity" | "latency";
  selected?: string;
  reason:
    "capacity" | "latency" | "cold" | "close" | "only" | "busy" | "offline";
  nodes: {
    id: string;
    name: string;
    provider_ms: number | null;
    rtt_ms: number | null;
    estimated_ms: number | null;
    samples: number;
  }[];
}
