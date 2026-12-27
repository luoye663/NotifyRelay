import { apiRequest } from "./client";

export interface AgentGroup {
  id: string;
  name: string;
  proxy: string;
  backlog?: number;
}
export interface Agent extends AgentGroup {
  group_id: string;
  priority: number;
  capacity: number;
  delivery: boolean;
  push: boolean;
  draining: boolean;
  address: string;
  wss_url: string;
}
export interface AgentStatus extends Agent {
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
  groups: AgentGroup[];
  nodes: AgentStatus[];
}
export const agentAPI = {
  list: (signal?: AbortSignal) =>
    apiRequest<Fleet>("/agents", { silent: true, signal }),
  change: (action: string, id: string, model?: AgentGroup) =>
    apiRequest<{ id: string; code?: string; expires_at?: number }>("/agents", {
      method: "POST",
      body: JSON.stringify({ action, id, [action]: model }),
    }),
};
