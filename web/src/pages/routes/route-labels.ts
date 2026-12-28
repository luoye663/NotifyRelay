import type { RouteTarget, RuleTrace } from "@/api/routes";

export function deliveryLabel(target: RouteTarget) {
  if (target.delivery_mode === "immediate") return "即时";
  const seconds = (target.aggregate_window_ms ?? 60000) / 1000;
  return (
    (seconds % 60 === 0 ? seconds / 60 + " 分钟" : seconds + " 秒") + "摘要"
  );
}

export function targetStatus(status: string, first?: number) {
  if (status === "duplicate") return "与第 " + first + " 条重复";
  const labels: Record<string, string> = {
    selected: "已选中",
    disabled: "目标停用",
    channel_disabled: "通道停用",
    channel_archived: "通道归档",
    template_disabled: "模板停用",
    template_archived: "模板归档",
  };
  return labels[status] ?? "不可用";
}

export function ruleStatus(trace: RuleTrace) {
  switch (trace.status) {
    case "matched":
      return trace.stop ? "命中并停止" : "已命中";
    case "missed":
      return "未命中";
    case "skipped":
      return "第 " + trace.stopped_by + " 条命中后跳过";
    case "disabled":
      return "已停用";
  }
}
