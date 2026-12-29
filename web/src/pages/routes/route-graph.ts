import { tr } from "@/i18n";
import type { Edge, Node } from "@xyflow/react";
import {
  conditionValue,
  fieldLabel,
  matchGroups,
  operationLabel,
} from "./route-conditions";
import { deliveryLabel, ruleStatus, targetStatus } from "./route-labels";
import { channelWidth, edgeID, nodeHeight, ruleWidth } from "./route-layout";
import type { WorkspaceProps } from "./route-workspace";

export type Card = Node<
  {
    title: string;
    detail: string;
    index?: number;
    status: string;
    info: string;
    active?: boolean;
    muted?: boolean;
    invalid?: boolean;
    archived?: boolean;
  },
  "card"
>;

export type Delivery = Edge<
  {
    offset: number;
    label: string;
    summary: string;
    digest: boolean;
    active: boolean;
    focused: boolean;
    warning: boolean;
    muted: boolean;
    open: () => void;
  },
  "delivery"
>;

export function graph({
  workspace: w,
  channelsById: byId,
  templates,
}: WorkspaceProps) {
  const nodes: Card[] = [];
  const edges: Delivery[] = [];
  const { result } = w.simulation;
  const templateNames = new Map(templates.map((t) => [t.id, t.name]));
  const counts = new Map<string, number>();
  const selected = new Set<string>();
  const labelRows = new Map<number, { y: number; edge: Delivery }[]>();
  const node = (id: string, width: number, data: Card["data"]) =>
    nodes.push({
      id,
      type: "card",
      width,
      height: nodeHeight,
      selected: w.selection.has(id),
      position: w.positions[id],
      data,
      ariaLabel: w.nodeTitle(id, data.title),
    });
  w.items.forEach((r, index) => {
    const trace = result?.draft.rules[index];
    const targets = r.targets ?? [];
    const conditions = matchGroups.flatMap((key) => r.match[key] ?? []);
    const first = conditions[0];
    const detail = first
      ? [
          fieldLabel(first.field),
          operationLabel(first.op),
          conditionValue(first.value),
          conditions.length > 1
            ? tr("routes.conditionCount", { number: conditions.length })
            : "",
        ].join(" ")
      : tr("routes.matchAllMessages");
    node(r.id!, ruleWidth, {
      index,
      title: r.name || tr("routes.untitledRule"),
      detail,
      status: trace
        ? ruleStatus(trace)
        : !r.enabled
          ? tr("agents.disabled")
          : r.stop_on_match
            ? tr("routes.stopOnMatch")
            : tr("channels.enabled"),
      info: tr("routes.links", { count: targets.length }),
      active: trace?.status === "matched",
      muted: trace ? trace.status !== "matched" : !r.enabled,
      invalid: w.invalidIndex === index || targets.some((t) => !t.template_id),
    });
    const parallel = new Map<string, number>();
    for (const t of targets) {
      const node = w.bindings[t.id!];
      parallel.set(node, (parallel.get(node) ?? 0) + 1);
    }
    for (const cid of parallel.keys())
      counts.set(cid, (counts.get(cid) ?? 0) + 1);
    targets.forEach((t, i) => {
      const id = edgeID(t),
        target = w.bindings[t.id!],
        ch = byId.get(t.channel_id);
      const total = parallel.get(target)!;
      const step = trace?.targets?.[i];
      const active = step?.status === "selected";
      if (active) selected.add(target);
      const unavailable = ch?.archived_at
        ? "channel_archived"
        : !ch?.enabled
          ? "channel_disabled"
          : t.unavailable_reason?.startsWith("template_")
            ? t.unavailable_reason
            : "";
      const label = !t.template_id
        ? tr("routes.needsSetup")
        : step
          ? targetStatus(step.status, step.first_rule)
          : !t.enabled
            ? tr("agents.disabled")
            : unavailable
              ? targetStatus(unavailable)
              : deliveryLabel(t);
      const template =
        templateNames.get(t.template_id) ?? tr("routes.needsSetup");
      const destination = w.nodeTitle(
        target,
        ch?.name ?? tr("routes.unknownChannel"),
      );
      const summary = `${r.name} → ${destination} · ${template} · ${label}`;
      const focused = w.focus === id;
      const edge: Delivery = {
        id,
        source: r.id!,
        target,
        type: "delivery",
        selected: focused,
        reconnectable: focused && w.nodeLabels.has(target) ? "target" : false,
        ariaLabel: summary,
        data: {
          offset: 0,
          label: total > 1 ? `${label} · ${template}` : label,
          summary,
          digest: t.delivery_mode === "digest",
          active,
          focused,
          warning:
            !t.template_id || !!unavailable || step?.status === "duplicate",
          muted: trace ? !active : !r.enabled || !t.enabled,
          open: () => w.select(id),
        },
      };
      edges.push(edge);
      const a = w.positions[r.id!],
        b = w.positions[target];
      if (!a || !b) return;
      const column = Math.round((a.x + b.x) / 240);
      const rows = labelRows.get(column) ?? [];
      rows.push({
        y: Math.abs(b.y - a.y) > 1000 ? a.y : (a.y + b.y) / 2,
        edge,
      });
      labelRows.set(column, rows);
    });
  });
  // 平行线和交叉线可能有相同中点。为同列的标签留出独立的点击区域。
  for (const rows of labelRows.values()) {
    rows.sort((a, b) => a.y - b.y);
    let last = -Infinity;
    for (const { y, edge } of rows) {
      const next = Math.max(y, last + 34);
      edge.data!.offset = next - y;
      last = next;
    }
  }
  for (const [key, channel] of Object.entries(w.instances)) {
    const ch = byId.get(channel);
    if (!ch) continue;
    const active = selected.has(key);
    node(key, channelWidth, {
      title: ch.name,
      detail: [ch.provider_type, w.nodeLabels.get(key), ch.short_id]
        .filter(Boolean)
        .join(" · "),
      status: ch.archived_at
        ? tr("channels.archived")
        : !ch.enabled
          ? tr("agents.disabled")
          : active
            ? tr("routes.selected")
            : tr("channels.enabled"),
      info: tr("routes.rules", { count: counts.get(key) ?? 0 }),
      archived: !!ch.archived_at,
      active,
      muted: !ch.enabled || !!ch.archived_at || (!!result && !active),
    });
  }
  // 同一端口可能有多条投递线，把当前连线的改接圆点置于其他线的命中区域之上。
  edges.sort((a, b) => Number(a.data!.focused) - Number(b.data!.focused));
  return { nodes, edges };
}
