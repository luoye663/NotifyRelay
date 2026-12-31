import type { CanvasPoint, Route, RouteSet, RouteTarget } from "@/api/routes";
import type { ChannelSummary } from "@/api/channels";
import type { MessageTemplate } from "@/api/templates";

import {
  conditionFromAPI,
  conditionPayload,
  matchGroups,
} from "./route-conditions";

export type Positions = Record<string, CanvasPoint>;
export type Snapshot = {
  items: Route[];
  positions: Positions;
  // 实例 ID → 真实通道 ID，投递目标 ID → 实例 ID。调序和删除兄弟连线都不改变终点。
  instances: Record<string, string>;
  bindings: Record<string, string>;
};

export const channelNode = (id: string) => "channel:" + id;
const instanceID = (node: string) => node.slice("channel:".length);
export const isChannel = (node: string) => node.startsWith("channel:");
export const edgeID = (target: RouteTarget) => "edge:" + target.id;
export const ruleWidth = 224;
export const channelWidth = 196;
export const nodeHeight = 94;
export const columnGap = 448;
const rowGap = 134;

let nextTarget = 0;
function targetWithID(t: RouteTarget): RouteTarget {
  return t.id ? t : { ...t, id: "draft:target:" + ++nextTarget };
}

function nodeAllocator(instances: Snapshot["instances"]) {
  let n = Object.keys(instances).length;
  return () => {
    do {
      n++;
    } while (instances[channelNode("n" + n)]);
    return channelNode("n" + n);
  };
}

// 节点编号只用于辨认同一通道的多个实例，刷新和规则调序时保持一致。
const nodeOrder = new Intl.Collator("en", { numeric: true });
export function groupNodes(instances: Snapshot["instances"], label: string) {
  const groups = new Map<string, string[]>();
  for (const [id, channel] of Object.entries(instances)) {
    const ids = groups.get(channel) ?? [];
    ids.push(id);
    groups.set(channel, ids);
  }
  const nodeLabels = new Map<string, string>();
  for (const ids of groups.values()) {
    if (ids.length < 2) continue;
    ids.sort(nodeOrder.compare);
    ids.forEach((id, i) => nodeLabels.set(id, label + (i + 1)));
  }
  function nodeTitle(id: string, name: string) {
    const label = nodeLabels.get(id);
    return label ? name + " · " + label : name;
  }
  return { groups, nodeLabels, nodeTitle };
}

function freePoint(positions: Positions, x: number, y: number) {
  const occupied = Object.values(positions).filter(
    (p) => Math.abs(p.x - x) < ruleWidth + 12,
  );
  let row = 0;
  while (
    occupied.some((p) => Math.abs(p.y - y - row * rowGap) < nodeHeight + 12)
  ) {
    row = row <= 0 ? 1 - row : -row;
  }
  return { x, y: y + row * rowGap };
}

// 共享节点归到最先引用它的规则组，后续规则只保留连线。组高由独立节点数决定。
export function placeNodes(draft: Snapshot, reset = false): Positions {
  const { items, instances, bindings } = draft;
  const positions: Positions = {};
  if (!reset) {
    for (const id of [...items.map((r) => r.id!), ...Object.keys(instances)]) {
      if (draft.positions[id]) positions[id] = draft.positions[id];
    }
  }
  // 全量排布时各组已留出足够空间，只在补齐部分坐标时检查碰撞。
  const hasSavedPositions = Object.keys(positions).length > 0;
  const point = (x: number, y: number) =>
    hasSavedPositions ? freePoint(positions, x, y) : { x, y };
  const pending = new Set(Object.keys(instances));
  let y = 0;
  for (const r of items) {
    const group = (r.targets ?? [])
      .map((t) => bindings[t.id!])
      .filter((id) => pending.delete(id));
    const offset = (Math.max(0, group.length - 1) * rowGap) / 2;
    const origin = (positions[r.id!] ??= point(0, y + offset));
    group.forEach((id, i) => {
      positions[id] ??= point(
        origin.x + columnGap,
        origin.y - offset + i * rowGap,
      );
    });
    y += Math.max(1, group.length) * rowGap;
  }
  for (const id of pending) {
    positions[id] ??= point(columnGap, y);
    y += rowGap;
  }
  return positions;
}

// 列表新增目标没有指定终点，优先复用本规则内的同通道实例，不跨规则自动合并。
export function reconcile(draft: Snapshot): Snapshot {
  const instances = { ...draft.instances };
  const allocate = nodeAllocator(instances);
  const bindings: Snapshot["bindings"] = {};
  const items = draft.items.map((r) => {
    const targets = r.targets?.map(targetWithID) ?? [];
    const local = new Map<string, string>();
    for (const t of targets) {
      const node = draft.bindings[t.id!];
      if (instances[node] === t.channel_id) {
        bindings[t.id!] = node;
        if (!local.has(t.channel_id)) local.set(t.channel_id, node);
      }
    }
    for (const t of targets) {
      if (bindings[t.id!]) continue;
      const node = local.get(t.channel_id) ?? allocate();
      instances[node] = t.channel_id;
      local.set(t.channel_id, node);
      bindings[t.id!] = node;
    }
    return r.targets?.some((t) => !t.id) ? { ...r, targets } : r;
  });
  const next = { ...draft, items, instances, bindings };
  return { ...next, positions: placeNodes(next) };
}

export function fromSet(set: RouteSet): Snapshot {
  const { layout } = set;
  const positions: Positions = {},
    instances: Snapshot["instances"] = {},
    bindings: Snapshot["bindings"] = {};
  layout?.rules.forEach((p, i) => {
    if (p) positions[set.items[i].id!] = p;
  });
  if (layout) {
    for (const [key, node] of Object.entries(layout.channel_nodes)) {
      const id = channelNode(key);
      positions[id] = { x: node.x, y: node.y };
      instances[id] = node.channel_id;
    }
  }
  const items = set.items.map((r, i) => ({
    ...r,
    targets:
      r.targets?.map((target, j) => {
        const t = targetWithID(target);
        const id = layout?.target_nodes[i][j];
        if (id) bindings[t.id!] = channelNode(id);
        return t;
      }) ?? null,
  }));
  return reconcile({ items, positions, instances, bindings });
}

export function toSet(
  base: RouteSet,
  { items, positions, instances, bindings }: Snapshot,
): RouteSet {
  const ids = new Set(items.map((r) => r.id));
  return {
    version: base.version,
    items: items.map((r) => {
      // 新建规则仅在浏览器中使用临时 ID，服务端根据数组顺序分配正式 ID。
      const item = { ...r };
      if (r.id?.startsWith("draft:")) delete item.id;
      if (r.targets)
        item.targets = r.targets.map((t) => {
          if (!t.id?.startsWith("draft:")) return t;
          const target = { ...t };
          delete target.id;
          return target;
        });
      // 输入期间保留多值条件中的末尾逗号，提交时再按 API 契约转为数组。
      for (const group of matchGroups) {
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
      channel_nodes: Object.fromEntries(
        Object.entries(instances).map(([id, channel_id]) => [
          instanceID(id),
          { channel_id, ...positions[id] },
        ]),
      ),
      target_nodes: items.map((r) =>
        (r.targets ?? []).map((t) => instanceID(bindings[t.id!])),
      ),
    },
  };
}

export function newTarget(
  channel: ChannelSummary,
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

export function addChannel(
  draft: Snapshot,
  channel: string,
  point?: CanvasPoint,
) {
  const allocate = nodeAllocator(draft.instances);
  const id = allocate();
  const next = { ...draft, instances: { ...draft.instances, [id]: channel } };
  next.positions = point
    ? { ...draft.positions, [id]: point }
    : placeNodes(next);
  return { next, id };
}

export function copyChannel(draft: Snapshot, id: string) {
  const { x, y } = draft.positions[id];
  return addChannel(
    draft,
    draft.instances[id],
    freePoint(draft.positions, x, y + rowGap),
  );
}

export function connect(
  draft: Snapshot,
  rule: Route,
  id: string,
  target: RouteTarget,
) {
  const t = targetWithID(target);
  const next = {
    ...draft,
    items: draft.items.map((r) =>
      r === rule ? { ...r, targets: [...(r.targets ?? []), t] } : r,
    ),
    bindings: { ...draft.bindings, [t.id!]: id },
  };
  return { next, edge: edgeID(t) };
}

export function reconnect(
  draft: Snapshot,
  target: RouteTarget,
  id: string,
): Snapshot {
  if (
    draft.instances[id] !== target.channel_id ||
    draft.bindings[target.id!] === id
  )
    return draft;
  return { ...draft, bindings: { ...draft.bindings, [target.id!]: id } };
}

export function splitChannel(draft: Snapshot, id: string): Snapshot {
  const instances = { ...draft.instances },
    bindings = { ...draft.bindings },
    positions = { ...draft.positions };
  const allocate = nodeAllocator(instances);
  let first = true;
  for (const r of draft.items) {
    const links = r.targets?.filter((t) => bindings[t.id!] === id);
    if (!links?.length) continue;
    if (first) {
      first = false;
      continue;
    }
    const node = allocate();
    const origin = positions[r.id!];
    instances[node] = instances[id];
    positions[node] = freePoint(positions, origin.x + columnGap, origin.y);
    for (const t of links) bindings[t.id!] = node;
  }
  return { ...draft, instances, bindings, positions };
}

export function removeSelection(draft: Snapshot, ids: ReadonlySet<string>) {
  const positions = { ...draft.positions },
    instances = { ...draft.instances },
    bindings = { ...draft.bindings };
  const channels = [...ids].filter((id) => instances[id]);
  for (const id of channels) {
    delete positions[id];
    delete instances[id];
  }
  const rules: Route[] = [];
  const items: Route[] = [];
  let links = 0;
  for (const rule of draft.items) {
    const selected = ids.has(rule.id!);
    // 按投递目标统计，同选连线两端只断开一次，同一通道的其他实例不受影响。
    const targets =
      rule.targets?.filter((t) => {
        if (!selected && !ids.has(bindings[t.id!]) && !ids.has(edgeID(t)))
          return true;
        delete bindings[t.id!];
        links++;
        return false;
      }) ?? null;
    if (selected) {
      delete positions[rule.id!];
      rules.push(rule);
    } else {
      items.push(
        targets?.length !== rule.targets?.length ? { ...rule, targets } : rule,
      );
    }
  }
  if (!rules.length && !channels.length && !links) return;
  const next: Snapshot = {
    items: rules.length || links ? items : draft.items,
    positions,
    instances,
    bindings,
  };
  return { next, rules, channels, links };
}
