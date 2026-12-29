import { tr } from "@/i18n";
import type { RouteTarget, RuleTrace } from "@/api/routes";

export function deliveryLabel(target: RouteTarget) {
  if (target.delivery_mode === "immediate") return tr("routes.immediate");
  const seconds = (target.aggregate_window_ms ?? 60000) / 1000;
  return tr("routes.digestInterval", {
    interval:
      seconds % 60 === 0
        ? seconds / 60 + tr("routes.min")
        : seconds + tr("channels.s"),
  });
}

export function targetStatus(status: string, first?: number) {
  if (status === "duplicate")
    return tr("routes.duplicateOfRule", { number: first });
  const labels: Record<string, string> = {
    selected: tr("routes.selected"),
    disabled: tr("routes.targetDisabled"),
    channel_disabled: tr("routes.channelDisabled"),
    channel_archived: tr("routes.channelArchived"),
    template_disabled: tr("routes.templateDisabled"),
    template_archived: tr("routes.templateArchived"),
  };
  return labels[status] ?? tr("routes.unavailable");
}

export function ruleStatus(trace: RuleTrace) {
  switch (trace.status) {
    case "matched":
      return trace.stop ? tr("routes.matchedAndStopped") : tr("routes.matched");
    case "missed":
      return tr("routes.unmatched");
    case "skipped":
      return tr("routes.ruleSkipped", { number: trace.stopped_by });
    case "disabled":
      return tr("agents.disabled");
  }
}
