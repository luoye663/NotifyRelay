import * as React from "react";
import { toast } from "sonner";
import {
  routeAPI,
  type Route,
  type RouteComparison,
  type RouteSet,
} from "@/api/routes";
import { APIError } from "@/api/client";

type History = { past: Route[][]; present: Route[]; future: Route[][] };
const initial = (items: Route[]): History => ({
  past: [],
  present: items,
  future: [],
});

export function moveRule(items: Route[], from: number, to: number) {
  if (to < 0 || to >= items.length || from === to) return items;
  const sorted = items.slice();
  sorted.splice(to, 0, ...sorted.splice(from, 1));
  return sorted.map((item, i) => ({ ...item, priority: (i + 1) * 10 }));
}

// 画布和列表共用整组草稿。每次确认编辑或完成拖动只记录一步。
export function useRouteSet(
  base: RouteSet,
  onSaved: (value: RouteSet) => void,
) {
  const [history, setHistory] = React.useState<History | null>(null);
  const [view, setView] = React.useState<"graph" | "list">("graph");
  const [saving, setSaving] = React.useState(false);
  const [testing, setTesting] = React.useState(false);
  const [invalidIndex, setInvalidIndex] = React.useState<number>();
  const [error, setError] = React.useState("");
  const [conflict, setConflict] = React.useState(false);
  const [result, setResult] = React.useState<RouteComparison>();
  const controller = React.useRef<AbortController | null>(null);
  React.useEffect(() => () => controller.current?.abort(), []);
  const items = history?.present ?? base.items;
  const dirty = items !== base.items;
  function payload(): RouteSet {
    const ids = new Set(items.map((item) => item.id));
    return {
      version: base.version,
      items,
      deleted_ids: base.items.flatMap((r) =>
        r.id && !ids.has(r.id) ? [r.id] : [],
      ),
    };
  }
  function clearTest() {
    controller.current?.abort();
    setTesting(false);
    setResult(undefined);
    setError("");
    setInvalidIndex(undefined);
  }
  function enter() {
    setHistory(initial(base.items));
    setView(window.matchMedia("(max-width: 767px)").matches ? "list" : "graph");
    setConflict(false);
    clearTest();
  }
  function exit() {
    setHistory(null);
    clearTest();
    setConflict(false);
  }
  function change(next: Route[]) {
    if (!history || saving || items === next) return;
    clearTest();
    setHistory({ past: [...history.past, items], present: next, future: [] });
  }
  function undo() {
    if (!history?.past.length || saving) return;
    clearTest();
    setHistory({
      past: history.past.slice(0, -1),
      present: history.past.at(-1)!,
      future: [items, ...history.future],
    });
  }
  function redo() {
    if (!history?.future.length || saving) return;
    clearTest();
    setHistory({
      past: [...history.past, items],
      present: history.future[0]!,
      future: history.future.slice(1),
    });
  }
  function edit(index: number, rule: Route) {
    const next = items.slice();
    next[index] = rule;
    // 手动改优先级时，同优先级的存量规则按数据库创建顺序匹配。
    next.sort(
      (a, b) =>
        a.priority - b.priority ||
        (a.created_at ? Date.parse(a.created_at) : Infinity) -
          (b.created_at ? Date.parse(b.created_at) : Infinity) ||
        (a.id ?? "").localeCompare(b.id ?? ""),
    );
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
    if (!dirty || saving || conflict) return;
    clearTest();
    setSaving(true);
    try {
      const res = await routeAPI.apply(payload());
      onSaved(res);
      setHistory(initial(res.items));
      toast.success("整组路由已生效");
    } catch (reason) {
      fail(reason);
    } finally {
      setSaving(false);
    }
  }
  return {
    active: !!history,
    items,
    dirty,
    view,
    setView,
    enter,
    exit,
    edit,
    change,
    undo,
    redo,
    canUndo: !!history?.past.length,
    canRedo: !!history?.future.length,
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
