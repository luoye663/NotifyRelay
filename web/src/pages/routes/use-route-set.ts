import * as React from "react";
import { toast } from "sonner";
import {
  routeAPI,
  type Route,
  type RouteComparison,
  type CanvasPoint,
  type RouteSet,
} from "@/api/routes";
import { APIError } from "@/api/client";

import {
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
  const [testing, setTesting] = React.useState(false);
  const [invalidIndex, setInvalidIndex] = React.useState<number>();
  const [error, setError] = React.useState("");
  const [conflict, setConflict] = React.useState(false);
  const [result, setResult] = React.useState<RouteComparison>();
  const controller = React.useRef<AbortController | null>(null);
  React.useEffect(() => () => controller.current?.abort(), []);
  const [focus, select] = React.useState<string>();
  const nextID = React.useRef(0);
  const draft = history.present;
  const { items, positions } = draft;
  const grouped = React.useMemo(
    () => groupNodes(draft.instances),
    [draft.instances],
  );
  const dirty = history.past.length > 0;
  const pending = items.findIndex((r) =>
    r.targets?.some((t) => !t.template_id),
  );
  const canSave = dirty && !saving && !conflict && pending < 0;
  function payload(): RouteSet {
    return toSet(base, draft);
  }
  function clearTest() {
    controller.current?.abort();
    setTesting(false);
    setResult(undefined);
    setError("");
    setInvalidIndex(undefined);
  }
  function reset() {
    select(undefined);
    setHistory(null);
    clearTest();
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
    if (items !== present.items) clearTest();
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
    if (present.items !== items) clearTest();
    setHistory({
      past: history.past.slice(0, -1),
      present,
      future: [history.present, ...history.future],
    });
  }
  function redo() {
    if (!history.future.length || saving) return;
    const present = history.future[0]!;
    if (present.items !== items) clearTest();
    setHistory({
      past: [...history.past, history.present],
      present,
      future: history.future.slice(1),
    });
  }
  function addRule(point?: CanvasPoint) {
    let n = 1;
    while (items.some((r) => r.name === "新规则 " + n)) n++;
    const id = "draft:" + ++nextID.current;
    const rule: Route = {
      id,
      name: "新规则 " + n,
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
  function fail(reason: unknown) {
    if (reason instanceof APIError && reason.details?.rule_index !== undefined)
      setInvalidIndex(Number(reason.details.rule_index));
    if (reason instanceof APIError && reason.code === "ROUTE_VERSION_CONFLICT")
      setConflict(true);
    else setError(reason instanceof Error ? reason.message : "操作失败");
  }
  async function test(input: string) {
    if (pending >= 0) return;
    clearTest();
    let message;
    try {
      message = JSON.parse(input);
      if (!message || typeof message !== "object" || Array.isArray(message))
        throw new Error();
    } catch {
      setError("请填写有效的 JSON 消息对象");
      return;
    }
    const request = new AbortController();
    controller.current = request;
    setTesting(true);
    try {
      const data = await routeAPI.previewSet(
        payload(),
        message,
        request.signal,
      );
      if (!request.signal.aborted) setResult(data);
    } catch (reason) {
      if (!request.signal.aborted) fail(reason);
    } finally {
      if (controller.current === request) setTesting(false);
    }
  }
  async function save() {
    if (!canSave) return false;
    clearTest();
    setSaving(true);
    try {
      const res = await routeAPI.apply(payload());
      onSaved(res);
      reset();
      toast.success("整组路由已生效");
      return true;
    } catch (reason) {
      fail(reason);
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
    select,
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
    testing,
    save,
    test,
    clearTest,
    result,
    error,
    invalidIndex,
    conflict,
  };
}

export type RouteWorkspace = ReturnType<typeof useRouteSet>;
