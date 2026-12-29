import { tr } from "@/i18n";
import * as React from "react";
import { toast } from "sonner";
import {
  routeAPI,
  type Route,
  type CanvasPoint,
  type RouteSet,
} from "@/api/routes";
import { APIError } from "@/api/client";
import { useRouteSimulation } from "./use-route-simulation";

import {
  edgeID,
  groupNodes,
  fromSet,
  reconcile,
  toSet,
  type Snapshot,
  type Positions,
} from "./route-layout";

type History = { past: Snapshot[]; present: Snapshot; future: Snapshot[] };
const initial = (set: RouteSet): History => ({
  past: [],
  present: fromSet(set),
  future: [],
});

export function moveRule(items: Route[], from: number, to: number) {
  if (!items[from] || !items[to] || from === to) return items;
  const sorted = items.slice();
  sorted.splice(to, 0, ...sorted.splice(from, 1));
  return sorted.map((item, i) => ({ ...item, priority: (i + 1) * 10 }));
}

// 从已加载的规则生成画布。只有编辑后才需要独立保存草稿和撤销历史。
export function useRouteSet(
  base: RouteSet,
  onSaved: (value: RouteSet) => void,
) {
  const original = React.useMemo(() => initial(base), [base]);
  const [changes, setHistory] = React.useState<History | null>(null);
  const history = changes ?? original;
  const [saving, setSaving] = React.useState(false);
  const [saveError, setSaveError] = React.useState<Error>();
  const [conflict, setConflict] = React.useState(false);
  const simulation = useRouteSimulation(
    (message, signal) => routeAPI.previewSet(payload(), message, signal),
    () => setConflict(true),
  );
  const error = simulation.error ?? saveError;
  const invalidIndex =
    error instanceof APIError && error.details?.rule_index !== undefined
      ? Number(error.details.rule_index)
      : undefined;
  // 节点可多选，单条连线和模拟面板独占选择。属性面板只跟随唯一的选中项。
  const [selection, setSelection] = React.useState(new Set<string>());
  const focus =
    selection.size === 1 ? selection.values().next().value : undefined;
  const nextID = React.useRef(0);
  const draft = history.present;
  const { items, positions } = draft;
  const nodeLabel = tr("routes.node");
  const grouped = React.useMemo(
    () => groupNodes(draft.instances, nodeLabel),
    [draft.instances, nodeLabel],
  );
  const dirty = history.past.length > 0;
  const pending = items.findIndex((r) =>
    r.targets?.some((t) => !t.template_id),
  );
  const canSave = dirty && !saving && !conflict && pending < 0;
  function select(id?: string) {
    if (focus === "trial" && id !== "trial") simulation.clear();
    setSelection(new Set(id ? [id] : []));
  }
  function selectNodes(changes: { id: string; selected: boolean }[]) {
    if (focus === "trial") simulation.clear();
    setSelection((old) => {
      const ids = new Set([...old].filter((id) => positions[id]));
      for (const { id, selected } of changes) {
        if (selected) ids.add(id);
        else ids.delete(id);
      }
      return ids;
    });
  }
  function keepSelection(present: Snapshot) {
    // 撤销新增或重做删除时清掉失效选择，防止后续复用节点 ID 时误删。
    const valid = [...selection].filter(
      (id) =>
        id === "trial" ||
        present.positions[id] ||
        (id.startsWith("edge:") &&
          present.items.some((r) => r.targets?.some((t) => edgeID(t) === id))),
    );
    if (valid.length !== selection.size) setSelection(new Set(valid));
  }
  function payload(): RouteSet {
    return toSet(base, draft);
  }
  function draftChanged(present: Snapshot) {
    // 仅改接通道实例时规则数组不变，但原来的高亮终点已不再适用。
    simulation.clear();
    if (items !== present.items) setSaveError(undefined);
  }
  function reset() {
    select(undefined);
    setHistory(null);
    setSaveError(undefined);
    setConflict(false);
  }
  function change(next: Route[], layout: Positions = positions) {
    if (items === next && layout === positions) return;
    const snapshot = { ...draft, items: next, positions: layout };
    const present = items === next ? snapshot : reconcile(snapshot);
    commit(present);
    return present;
  }
  function commit(present: Snapshot) {
    if (saving || present === draft) return;
    draftChanged(present);
    setHistory({
      past: [...history.past, history.present],
      present,
      future: [],
    });
  }
  // 面板展开后才能确定新节点的落点。只修正这次新增的快照，撤销、重做仍各需一步。
  function placeNewNode(id: string, point: CanvasPoint) {
    setHistory((h) => {
      if (
        !h ||
        h.present !== draft ||
        !positions[id] ||
        h.past.at(-1)?.positions[id]
      )
        return h;
      return {
        ...h,
        present: { ...draft, positions: { ...positions, [id]: point } },
      };
    });
  }
  function undo() {
    if (!history.past.length || saving) return;
    const present = history.past.at(-1)!;
    keepSelection(present);
    draftChanged(present);
    setHistory({
      past: history.past.slice(0, -1),
      present,
      future: [history.present, ...history.future],
    });
  }
  function redo() {
    if (!history.future.length || saving) return;
    const present = history.future[0]!;
    keepSelection(present);
    draftChanged(present);
    setHistory({
      past: [...history.past, history.present],
      present,
      future: history.future.slice(1),
    });
  }
  function addRule(point?: CanvasPoint) {
    let n = 1;
    while (items.some((r) => r.name === tr("routes.newRule2") + n)) n++;
    const id = "draft:" + ++nextID.current;
    const rule: Route = {
      id,
      name: tr("routes.newRule2") + n,
      priority: (items.at(-1)?.priority ?? 0) + 10,
      enabled: false,
      stop_on_match: false,
      match: {},
      targets: [],
    };
    const next = change(
      [...items, rule],
      point ? { ...positions, [id]: point } : positions,
    )!;
    select(id);
    return { id, next };
  }
  function edit(index: number, rule: Route) {
    const next = items.slice();
    next[index] = rule;
    change(next);
  }
  async function save() {
    if (!canSave) return false;
    simulation.clear();
    setSaveError(undefined);
    setSaving(true);
    try {
      const res = await routeAPI.apply(payload());
      onSaved(res);
      reset();
      toast.success(tr("routes.routingRulesApplied"));
      return true;
    } catch (reason) {
      if (
        reason instanceof APIError &&
        reason.code === "ROUTE_VERSION_CONFLICT"
      )
        setConflict(true);
      else
        setSaveError(
          reason instanceof Error
            ? reason
            : new Error(tr("channels.operationFailed")),
        );
      return false;
    } finally {
      setSaving(false);
    }
  }
  return {
    draft,
    commit,
    ...draft,
    ...grouped,
    focus,
    selection,
    select,
    selectNodes,
    addRule,
    placeNewNode,
    pending,
    dirty,
    canSave,
    reset,
    edit,
    change,
    undo,
    redo,
    canUndo: dirty,
    canRedo: !!history.future.length,
    saving,
    save,
    simulation,
    error: error?.message ?? "",
    invalidIndex,
    conflict,
  };
}

export type RouteWorkspace = ReturnType<typeof useRouteSet>;
