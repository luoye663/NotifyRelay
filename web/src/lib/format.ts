const dateFormatter = new Intl.DateTimeFormat(undefined, {
  dateStyle: "medium",
  timeStyle: "medium",
});

export function formatDate(value?: string | number | null) {
  return value ? dateFormatter.format(new Date(value)) : "-";
}

// 保留非零的长尾，接近全量时避免四舍五入掩盖失败。
export function formatRatio(value: number, total: number) {
  if (!total) return "—";
  const percent = (value * 100) / total;
  if (percent > 0 && percent < 1) return "<1%";
  if (percent > 99 && percent < 100) return ">99%";
  return Number(percent.toFixed(1)) + "%";
}

export function formatBytes(value: number) {
  if (value < 1024) return `${value} B`;
  const units = ["KiB", "MiB", "GiB", "TiB"];
  let amount = value / 1024;
  let index = 0;
  while (amount >= 1024 && index < units.length - 1) {
    amount /= 1024;
    index++;
  }
  return `${amount.toFixed(1)} ${units[index]}`;
}

export function datetimeLocalFromMillis(value: unknown) {
  const millis = Number(value);
  if (!Number.isFinite(millis) || millis <= 0) return "";
  const date = new Date(millis);
  const pad = (part: number) => String(part).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

export function millisFromDatetimeLocal(value: string) {
  if (!value) return "";
  const millis = new Date(value).getTime();
  return Number.isFinite(millis) ? String(millis) : "";
}

const statusLabels: Record<string, string> = {
  external: "外部 API",
  internal: "系统内部",
  backlog: "待处理",
  succeeded_or_dead: "成功或死信",
  admin: "管理员",
  system: "系统",
  api_token: "API 令牌",
  running: "投递中",
  permanent_failure: "永久失败",
  abandoned: "已中断",
  accepted: "已接收",
  aggregated: "已汇总",
  cancelled: "已取消",
  completed: "已完成",
  critical: "严重",
  dead: "死信",
  debug: "调试",
  degraded: "降级",
  error: "异常",
  failed: "失败",
  flushed: "已输出",
  healthy: "正常",
  info: "信息",
  no_route: "未匹配路由",
  open: "开放",
  partial: "部分完成",
  pending: "等待中",
  processing: "处理中",
  retry: "等待重试",
  routed: "已路由",
  skipped: "已跳过",
  succeeded: "成功",
  success: "成功",
  unknown: "未知",
  warning: "警告",
};

export function displayStatus(value: string) {
  return statusLabels[value] ?? value;
}

export type SemanticTone =
  "success" | "warning" | "danger" | "info" | "neutral";

export function statusTone(value: string): SemanticTone {
  switch (value) {
    case "succeeded":
    case "success":
    case "completed":
    case "healthy":
    case "flushed":
    case "enabled":
    case "active":
      return "success";
    case "warning":
    case "pending":
    case "retry":
    case "degraded":
    case "partial":
    case "disabled":
    case "expired":
    case "no_route":
      return "warning";
    case "permanent_failure":
    case "abandoned":
    case "error":
    case "failed":
    case "dead":
    case "critical":
    case "revoked":
      return "danger";
    case "processing":
    case "info":
    case "routed":
    case "accepted":
    case "aggregated":
    case "open":
      return "info";
    default:
      return "neutral";
  }
}

export function truncateText(value = "", maxLength = 64) {
  const chars = Array.from(value.trim());
  return chars.length > maxLength
    ? `${chars.slice(0, maxLength).join("")}…`
    : chars.join("");
}

function trimNumber(value: number, maxDecimals = 2) {
  return Number(value.toFixed(maxDecimals)).toString();
}

export function formatRatePerSecond(rps: number): string {
  if (!Number.isFinite(rps) || rps <= 0) return "-";
  return `${trimNumber(rps, 2)} 次/秒`;
}

export function shortRateInterval(rps: number): string {
  if (!Number.isFinite(rps) || rps <= 0 || rps >= 1) return "";
  const secondsPerMsg = 1 / rps;
  const isExactSeconds =
    Math.abs(secondsPerMsg - Math.round(secondsPerMsg)) < 0.01;
  return isExactSeconds
    ? `每 ${Math.round(secondsPerMsg)} 秒 1 次`
    : `约每 ${trimNumber(secondsPerMsg, 1)} 秒 1 次`;
}

export function describeRatePerSecond(rps: number): string {
  if (!Number.isFinite(rps) || rps <= 0) return "";
  if (rps < 1) {
    const secLabel = shortRateInterval(rps);
    const perMinute = rps * 60;
    const isExactMin = Math.abs(perMinute - Math.round(perMinute)) < 0.05;
    const minLabel = isExactMin
      ? `${Math.round(perMinute)} 次/分`
      : `约 ${trimNumber(perMinute, 1)} 次/分`;
    return `${secLabel}（${minLabel}）`;
  }
  const perMinute = rps * 60;
  if (perMinute <= 600) {
    return `每秒 ${trimNumber(rps, 2)} 次（${Math.round(perMinute)} 次/分）`;
  }
  return `每秒 ${trimNumber(rps, 2)} 次`;
}
