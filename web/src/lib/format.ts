import { tr, dateFormat } from "@/i18n";
const dateFormatter = dateFormat({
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
  get external() {
    return tr("common.externalApi");
  },
  get internal() {
    return tr("common.internal");
  },
  get backlog() {
    return tr("common.backlog");
  },
  get succeeded_or_dead() {
    return tr("common.succeededOrDead");
  },
  get admin() {
    return tr("common.administrator");
  },
  get system() {
    return tr("common.system");
  },
  get api_token() {
    return tr("common.apiToken");
  },
  get running() {
    return tr("common.delivering");
  },
  get permanent_failure() {
    return tr("common.permanentFailure");
  },
  get abandoned() {
    return tr("common.abandoned");
  },
  get accepted() {
    return tr("common.accepted");
  },
  get aggregated() {
    return tr("common.aggregated");
  },
  get cancelled() {
    return tr("common.cancelled");
  },
  get completed() {
    return tr("common.completed");
  },
  get critical() {
    return tr("common.critical");
  },
  get dead() {
    return tr("common.deadLetter");
  },
  get debug() {
    return tr("common.debug");
  },
  get degraded() {
    return tr("common.degraded");
  },
  get error() {
    return tr("common.error");
  },
  get failed() {
    return tr("common.failed");
  },
  get flushed() {
    return tr("common.flushed");
  },
  get healthy() {
    return tr("common.healthy");
  },
  get info() {
    return tr("common.info");
  },
  get no_route() {
    return tr("common.noMatchingRoute");
  },
  get open() {
    return tr("common.open");
  },
  get partial() {
    return tr("common.partiallyComplete");
  },
  get pending() {
    return tr("common.pending");
  },
  get processing() {
    return tr("common.processing");
  },
  get retry() {
    return tr("common.awaitingRetry");
  },
  get routed() {
    return tr("common.routed");
  },
  get skipped() {
    return tr("common.skipped");
  },
  get succeeded() {
    return tr("common.success");
  },
  get success() {
    return tr("common.success");
  },
  get unknown() {
    return tr("common.unknown");
  },
  get warning() {
    return tr("common.warning");
  },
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
  return tr("common.s2", { value1: trimNumber(rps, 2) });
}

export function shortRateInterval(rps: number): string {
  if (!Number.isFinite(rps) || rps <= 0 || rps >= 1) return "";
  const secondsPerMsg = 1 / rps;
  const isExactSeconds =
    Math.abs(secondsPerMsg - Math.round(secondsPerMsg)) < 0.01;
  return isExactSeconds
    ? tr("common.onceEveryS", { value1: Math.round(secondsPerMsg) })
    : tr("common.aboutOnceEveryS", { value1: trimNumber(secondsPerMsg, 1) });
}

export function describeRatePerSecond(rps: number): string {
  if (!Number.isFinite(rps) || rps <= 0) return "";
  if (rps < 1) {
    const secLabel = shortRateInterval(rps);
    const perMinute = rps * 60;
    const isExactMin = Math.abs(perMinute - Math.round(perMinute)) < 0.05;
    const minLabel = isExactMin
      ? tr("common.min", { value1: Math.round(perMinute) })
      : tr("common.aboutMin", { value1: trimNumber(perMinute, 1) });
    return secLabel + tr("common.inParentheses", { text: minLabel });
  }
  const perMinute = rps * 60;
  if (perMinute <= 600) {
    return tr("common.sMin", {
      value1: trimNumber(rps, 2),
      value2: Math.round(perMinute),
    });
  }
  return tr("common.s3", { value1: trimNumber(rps, 2) });
}
