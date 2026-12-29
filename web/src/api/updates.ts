import { apiRequest } from "./client";
export interface UpdateStep {
  stage: string;
  at: number;
  result: "running" | "success" | "failed" | "cancelled" | "rolled_back";
  error?: string;
}

export interface UpdateStatus {
  current_version: string;
  base_version: string;
  latest_version?: string;
  target_version?: string;
  task_id?: string;
  timeline?: {
    task_id: string;
    target_version: string;
    steps: UpdateStep[];
  };
  platform: string;
  available: boolean;
  notes?: string;
  published_at?: string;
  checked_at?: number;
  checking?: boolean;
  check_error?: string;
  size?: number;
  disabled?: string;
  stage: string;
  error?: string;
  downloaded_bytes: number;
  total_bytes: number;
  speed_bytes_per_second: number;
}

export const downloadStages = [
  "verifying",
  "downloading",
  "checksum",
  "extracting",
  "version_check",
];

export type Action = "check" | "download" | "cancel" | "restart";
export function updates(
  id?: string,
  action?: Action,
  status?: UpdateStatus,
  token?: string,
) {
  const path = id
    ? "/agents/" + encodeURIComponent(id) + "/update"
    : "/updates";
  const target =
    action === "download" ? status?.latest_version : status?.target_version;
  return apiRequest<UpdateStatus>(path + (action ? "/" + action : ""), {
    silent: true,
    method: action ? "POST" : "GET",
    body:
      action && action !== "check"
        ? JSON.stringify({ target_version: target, task_id: status?.task_id })
        : undefined,
    headers: token ? { "X-Reauth-Token": token } : {},
    cache: "no-store",
  });
}
