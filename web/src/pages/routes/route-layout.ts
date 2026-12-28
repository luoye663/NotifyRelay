import type { CanvasPoint, Route, RouteSet, RouteTarget } from "@/api/routes";
import type { Channel } from "@/api/channels";
import type { MessageTemplate } from "@/api/templates";

import { conditionFromAPI, conditionPayload, GROUPS } from "./route-conditions";

export type Positions = Record<string, CanvasPoint>;
export type Snapshot = { items: Route[]; positions: Positions };

export const channelNode = (id: string) => "channel:" + id;
export const channelID = (node: string) => node.slice("channel:".length);
export const isChannel = (node: string) => node.startsWith("channel:");
export const edgeID = (rule: Route, index: number) =>
  "edge:" + rule.id + ":" + index;
export const ruleWidth = 224;
export const channelWidth = 196;
export const nodeHeight = 94;
export const columnGap = 448;
const rowGap = 134;

// 布局按稳定 ID 维护。补齐旧版配置和列表中新增的节点，已有坐标优先。
export function placeNodes(
  items: Route[],
  existing: Positions,
  reset = false,
  extraChannel?: string,
): Positions {
  const positions: Positions = {};
  const channels = new Set(
    items.flatMap((r) =>
      (r.targets ?? []).map((t) => channelNode(t.channel_id)),
    ),
  );
  for (const key of Object.keys(existing))
    if (isChannel(key)) channels.add(key);
  if (extraChannel) channels.add(extraChannel);
  const rules = items.map((r) => r.id!);
  if (!reset) {
    for (const id of [...rules, ...channels])
      if (existing[id]) positions[id] = existing[id];
  }
  function column(ids: string[], x: number, offset: number) {
    ids.forEach((id, i) => {
      if (positions[id]) return;
      let y = (i + offset) * rowGap;
      while (
        Object.values(positions).some(
          (p) =>
            Math.abs(p.x - x) < ruleWidth + 12 &&
            Math.abs(p.y - y) < nodeHeight + 12,
        )
      )
        y += rowGap;
      positions[id] = { x, y };
    });
  }
  column(rules, 0, 0);
  column(
    [...channels],
    columnGap,
    Math.min(1, Math.max(0, (rules.length - channels.size) / 2)),
  );
  return positions;
}

export function fromSet(set: RouteSet): Snapshot {
  const positions: Positions = {};
  set.layout?.rules.forEach((p, i) => {
    if (p) positions[set.items[i].id!] = p;
  });
  for (const [id, p] of Object.entries(set.layout?.channels ?? {}))
    positions[channelNode(id)] = p;
  return { items: set.items, positions: placeNodes(set.items, positions) };
}

export function toSet(
  base: RouteSet,
  { items, positions }: Snapshot,
): RouteSet {
  const ids = new Set(items.map((r) => r.id));
  const channels = Object.entries(positions)
    .filter(([id]) => isChannel(id))
    .map(([id, p]) => [channelID(id), p]);
  return {
    version: base.version,
    items: items.map((r) => {
      // 新建规则仅在浏览器中使用临时 ID，服务端根据数组顺序分配正式 ID。
      const item = { ...r };
      if (r.id?.startsWith("draft:")) delete item.id;
      // 输入期间保留多值条件中的末尾逗号，提交时再按 API 契约转为数组。
      for (const [group] of GROUPS) {
        const conditions = item.match[group];
        if (
          conditions?.some(
            (c) =>
              ["in", "not_in"].includes(c.op) && typeof c.value === "string",
          )
        ) {
          item.match = {
            ...item.match,
            [group]: conditions.map((c) =>
              typeof c.value === "string"
                ? conditionPayload(conditionFromAPI(c))
                : c,
            ),
          };
        }
      }
      return item;
    }),
    deleted_ids: base.items.flatMap((r) =>
      r.id && !ids.has(r.id) ? [r.id] : [],
    ),
    layout: {
      rules: items.map((r) => positions[r.id!]),
      channels: Object.fromEntries(channels),
    },
  };
}

export function newTarget(
  channel: Channel,
  templates: MessageTemplate[],
): RouteTarget {
  // 与直发的模板选择顺序保持一致，Fake 内置文本只用于兜底。
  const defaults = templates
    .filter(
      (t) =>
        t.enabled &&
        !t.archived_at &&
        t.provider_type === channel.provider_type,
    )
    .sort(
      (a, b) =>
        Number(a.id === "builtin.fake.text") -
          Number(b.id === "builtin.fake.text") ||
        Number(b.is_builtin) - Number(a.is_builtin) ||
        Date.parse(a.created_at) - Date.parse(b.created_at) ||
        (a.id < b.id ? -1 : 1),
    );
  return {
    channel_id: channel.id,
    template_id: defaults[0]?.id ?? "",
    enabled: true,
    delivery_mode: "immediate",
    delivery_priority: 0,
  };
}

export function removeChannel(draft: Snapshot, id: string): Snapshot {
  const positions = { ...draft.positions };
  delete positions[channelNode(id)];
  return {
    positions,
    items: draft.items.map((r) =>
      r.targets?.some((t) => t.channel_id === id)
        ? { ...r, targets: r.targets.filter((t) => t.channel_id !== id) }
        : r,
    ),
  };
}
