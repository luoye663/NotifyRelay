import * as React from "react";
import {
  Background,
  Handle,
  Position,
  ReactFlow,
  ReactFlowProvider,
  useReactFlow,
  type Edge,
  type Node,
  type NodeProps,
  type XYPosition,
} from "@xyflow/react";
import "@xyflow/react/dist/style.css";
import {
  ArrowDown,
  ArrowUp,
  ChevronDown,
  ChevronRight,
  ChevronsDownUp,
  ChevronsUpDown,
  CircleCheck,
  Clock3,
  GripVertical,
  Inbox,
  Maximize,
  Minus,
  Plus,
  Search,
  Send,
  Trash2,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";
import type { Route, RouteTarget } from "@/api/routes";
import type { WorkspaceProps } from "./route-workspace";
import { deliveryLabel, ruleStatus, targetStatus } from "./route-labels";
import { moveRule } from "./use-route-set";

type Card = Node<
  {
    kind: "entry" | "end" | "rule" | "target";
    index: number;
    title: string;
    subtitle?: string;
    status?: string;
    tone?: "success" | "warning" | "neutral" | "danger";
    folded?: boolean;
    stopped?: boolean;
    count?: number;
    target?: RouteTarget;
    open?: () => void;
    toggle?: () => void;
    add?: () => void;
    remove?: () => void;
  },
  "card"
>;

const quiet = {
  background: "transparent",
  border: "none",
  pointerEvents: "none" as const,
};
function CardNode({ data: d, dragging }: NodeProps<Card>) {
  const marker = d.kind === "entry" || d.kind === "end";
  const rule = d.kind === "rule";
  const highlight = d.tone === "success";
  const inactive = d.tone === "neutral";
  const Icon =
    d.kind === "entry"
      ? Inbox
      : d.kind === "end"
        ? CircleCheck
        : d.target?.delivery_mode === "digest"
          ? Clock3
          : Send;
  return (
    <div
      className={cn(
        "relative flex h-full items-center gap-2 rounded-xl border bg-card text-foreground shadow-xs transition-colors",
        marker
          ? "justify-center rounded-full px-3"
          : "px-3 hover:border-indigo-400 dark:hover:border-indigo-400",
        highlight && "border-emerald-500 bg-emerald-50 dark:bg-emerald-950",
        inactive && "border-dashed bg-muted text-muted-foreground",
        d.tone === "warning" && "border-amber-500",
        d.tone === "danger" && "border-destructive",
        dragging && "shadow-xl ring-2 ring-indigo-400",
      )}
    >
      {d.kind !== "entry" && (
        <Handle
          type="target"
          id="in"
          position={d.kind === "target" ? Position.Left : Position.Top}
          isConnectable={d.kind === "target"}
          style={
            d.kind === "target"
              ? {
                  width: 9,
                  height: 9,
                  background: "var(--muted-foreground)",
                  borderColor: "var(--card)",
                }
              : quiet
          }
        />
      )}
      {rule ? (
        <>
          <div
            className="route-grip mr-0.5 -ml-1 cursor-grab self-stretch content-center text-muted-foreground active:cursor-grabbing"
            title="拖动调整顺序"
          >
            <GripVertical className="size-4" />
          </div>
          <div className="min-w-0 flex-1 space-y-1">
            <div className="flex items-center gap-1.5">
              <span className="shrink-0 text-caption font-semibold text-indigo-600 tabular-nums dark:text-indigo-300">
                {String(d.index + 1).padStart(2, "0")}
              </span>
              <button
                className="min-w-0 flex-1 cursor-pointer truncate text-left text-sm font-semibold hover:underline"
                onClick={d.open}
                title={d.title}
              >
                {d.title}
              </button>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label={"删除 " + d.title}
                onClick={d.remove}
              >
                <Trash2 />
              </Button>
            </div>
            {!d.folded && (
              <button
                className="block w-full cursor-pointer truncate text-left text-caption text-muted-foreground"
                onClick={d.open}
                title={d.subtitle}
              >
                {d.subtitle}
              </button>
            )}
            <div className="flex items-center justify-between gap-1">
              {d.status ? (
                <Badge variant={d.tone}>{d.status}</Badge>
              ) : (
                <span className="text-caption text-muted-foreground">
                  {d.stopped ? "命中后停止" : "命中后继续"}
                </span>
              )}
              <button
                className="flex cursor-pointer items-center gap-0.5 text-caption text-muted-foreground hover:text-foreground"
                aria-expanded={!d.folded}
                onClick={d.toggle}
              >
                {d.count} 个目标
                {d.folded ? (
                  <ChevronRight className="size-3.5" />
                ) : (
                  <ChevronDown className="size-3.5" />
                )}
              </button>
            </div>
          </div>
          <Handle
            type="source"
            position={Position.Right}
            id="out"
            className="route-source"
            aria-label={"从 " + d.title + " 拖出连线"}
            title="向右拖出连线添加目标"
            style={{
              width: 14,
              height: 14,
              background: "#6366f1",
              border: "2px solid var(--card)",
            }}
          />
          <button
            aria-label={"为 " + d.title + " 添加目标"}
            title="添加投递目标"
            className="nodrag absolute top-1/2 -right-10 grid size-6 -translate-y-1/2 cursor-pointer place-items-center rounded-full border border-indigo-300 bg-card text-indigo-600 hover:bg-indigo-50 dark:text-indigo-300 dark:hover:bg-indigo-950"
            onClick={d.add}
          >
            <Plus className="size-3.5" />
          </button>
        </>
      ) : marker ? (
        <>
          <Icon className="size-4 text-indigo-600 dark:text-indigo-300" />
          <span className="text-label font-medium">{d.title}</span>
        </>
      ) : (
        <button
          className="flex min-w-0 flex-1 cursor-pointer items-center gap-2.5 text-left"
          onClick={d.open}
          title={d.title + " · " + d.subtitle}
        >
          <span
            className={cn(
              "grid size-8 shrink-0 place-items-center rounded-lg bg-indigo-50 text-indigo-700 dark:bg-indigo-500/15 dark:text-indigo-300",
              highlight &&
                "bg-emerald-100 text-emerald-800 dark:bg-emerald-500/15 dark:text-emerald-300",
            )}
          >
            <Icon className="size-4" />
          </span>
          <span className="min-w-0 flex-1 space-y-1">
            <span className="flex items-center gap-1">
              <span className="flex-1 truncate text-sm font-medium">
                {d.title}
              </span>
              {d.status && <Badge variant={d.tone}>{d.status}</Badge>}
            </span>
            <span className="block truncate text-caption text-muted-foreground">
              {d.subtitle}
            </span>
          </span>
        </button>
      )}
      {(rule || d.kind === "entry") && (
        <Handle
          type="source"
          position={Position.Bottom}
          id="next"
          isConnectable={false}
          style={quiet}
        />
      )}
    </div>
  );
}
const types = { card: React.memo(CardNode) };
const width = 694;
const ruleID = (r: Route, i: number) => r.id ?? "new-" + i;

function conditionText(rule: Route) {
  const conditions = (["all", "any", "none"] as const).flatMap((key) =>
    (rule.match[key] ?? []).map(
      (c) =>
        (key === "none" ? "排除 " : key === "any" ? "任一 " : "") +
        c.field +
        " " +
        (c.op === "eq" ? "=" : c.op) +
        " " +
        (c.value ?? ""),
    ),
  );
  return conditions.join(" · ") || "匹配所有消息";
}

function graph(
  props: WorkspaceProps,
  folded: Set<string>,
  toggle: (id: string) => void,
) {
  const { workspace: w, channels, templates, onEdit, onRemove } = props;
  const channelMap = new Map(channels.map((c) => [c.id, c]));
  const templateMap = new Map(templates.map((t) => [t.id, t]));
  const nodes: Card[] = [];
  const edges: Edge[] = [];
  const rows: { y: number; name: string; id: string }[] = [];
  const addNode = (
    id: string,
    x: number,
    y: number,
    width: number,
    height: number,
    data: Card["data"],
  ) => {
    nodes.push({
      id,
      type: "card",
      position: { x, y: y - height / 2 },
      width,
      height,
      data,
      draggable: data.kind === "rule",
      dragHandle: ".route-grip",
      selectable: false,
    });
  };
  function link(
    source: string,
    target: string,
    branch: boolean,
    state: "normal" | "selected" | "muted" | "warning",
  ) {
    edges.push({
      id: source + "->" + target,
      source,
      target,
      sourceHandle: branch ? "out" : "next",
      targetHandle: "in",
      type: branch ? "default" : "straight",
      style: {
        stroke:
          state === "selected"
            ? "#10b981"
            : state === "warning"
              ? "#d97706"
              : state === "muted"
                ? "#94a3b8"
                : "#818cf8",
        strokeWidth: state === "selected" ? 2.5 : 1.6,
        strokeDasharray: state === "muted" ? "5 4" : undefined,
      },
    });
  }
  addNode("entry", 77, 22, 146, 42, {
    kind: "entry",
    title: "消息接入",
    index: -1,
  });
  let top = 88,
    previous = "entry",
    stopped = false;
  w.items.forEach((r, i) => {
    const id = ruleID(r, i);
    const closed = folded.has(id);
    const trace = w.result?.draft.rules[i];
    const targets = r.targets ?? [];
    const height = closed ? 78 : 110;
    const span = closed ? height : Math.max(height, targets.length * 86 - 12);
    const y = top + span / 2;
    const description = conditionText(r);
    const names = targets
      .map((t) =>
        [
          channelMap.get(t.channel_id)?.name,
          templateMap.get(t.template_id)?.name,
        ].join(" "),
      )
      .join(" ");
    rows.push({
      id,
      y,
      name: (r.name + " " + description + " " + names).toLowerCase(),
    });
    addNode(id, 0, y, 300, height, {
      kind: "rule",
      index: i,
      title: r.name,
      subtitle: description,
      stopped: r.stop_on_match,
      count: targets.length,
      folded: closed,
      status:
        w.invalidIndex === i
          ? "配置错误"
          : trace
            ? ruleStatus(trace)
            : !r.enabled
              ? "已停用"
              : undefined,
      tone:
        w.invalidIndex === i
          ? "danger"
          : trace?.status === "matched"
            ? "success"
            : trace || !r.enabled
              ? "neutral"
              : undefined,
      open: () => onEdit(r),
      toggle: () => toggle(id),
      remove: () => onRemove(r),
      add: () => onEdit(r, targets.length, newTarget()),
    });
    link(
      previous,
      id,
      false,
      !r.enabled || stopped ? "muted" : trace ? "selected" : "normal",
    );
    stopped = stopped || !!trace?.stop;
    if (!closed)
      targets.forEach((target, j) => {
        const targetID = id + "-t-" + j;
        const ch = channelMap.get(target.channel_id);
        const tpl = templateMap.get(target.template_id);
        const step = trace?.targets?.[j];
        const status =
          step?.status ??
          (!target.enabled
            ? "disabled"
            : !ch || ch.archived_at
              ? "channel_archived"
              : !ch.enabled
                ? "channel_disabled"
                : !tpl || tpl.archived_at
                  ? "template_archived"
                  : !tpl.enabled
                    ? "template_disabled"
                    : undefined);
        const tone =
          status === "selected"
            ? "success"
            : status
              ? "warning"
              : trace || !r.enabled
                ? "neutral"
                : undefined;
        addNode(
          targetID,
          398,
          y + (j - (targets.length - 1) / 2) * 86,
          296,
          74,
          {
            kind: "target",
            index: i,
            title: ch?.name ?? "未知通道",
            subtitle: deliveryLabel(target) + " · " + (tpl?.name ?? "未知模板"),
            target,
            open: () => onEdit(r, j),
            tone,
            status: status ? targetStatus(status, step?.first_rule) : undefined,
          },
        );
        link(
          id,
          targetID,
          true,
          tone === "success"
            ? "selected"
            : tone === "warning"
              ? "warning"
              : tone === "neutral"
                ? "muted"
                : "normal",
        );
      });
    previous = id;
    top += span + 44;
  });
  addNode("end", 77, top + 21, 146, 42, {
    kind: "end",
    title: "匹配结束",
    index: -1,
  });
  link(
    previous,
    "end",
    false,
    stopped ? "muted" : w.result ? "selected" : "normal",
  );
  return { nodes, edges, rows };
}

function newTarget(copy?: RouteTarget): RouteTarget {
  return {
    channel_id: copy?.channel_id ?? "",
    template_id: copy?.template_id ?? "",
    enabled: true,
    delivery_mode: "immediate",
    delivery_priority: 0,
    aggregate_max_items: 100,
    aggregate_overflow: "count_only",
  };
}

function Board(props: WorkspaceProps) {
  const { workspace: w, onEdit } = props;
  const flow = useReactFlow<Card>();
  const [folded, setFolded] = React.useState<Set<string>>(new Set());
  const [search, setSearch] = React.useState("");
  const [cursor, setCursor] = React.useState(0);
  const [drag, setDrag] = React.useState<{
    id: string;
    position: XYPosition;
  }>();
  const container = React.useRef<HTMLDivElement>(null);
  const layout = React.useMemo(
    () =>
      graph(props, folded, (id) =>
        setFolded((prev) => {
          const next = new Set(prev);
          if (!next.delete(id)) next.add(id);
          return next;
        }),
      ),
    [props, folded],
  );
  const hits = layout.rows.filter((row) =>
    row.name.includes(search.trim().toLowerCase()),
  );
  const center = React.useCallback(
    (y?: number) => {
      const el = container.current;
      if (!el) return;
      // 只按宽度缩放。按整个长图适配会让大量规则缩成无法阅读的文字。
      const zoom = Math.min(1, Math.max(0.42, (el.clientWidth - 42) / width));
      void flow.setViewport({
        x: Math.max(24, (el.clientWidth - width * zoom) / 2),
        y: y === undefined ? 35 : el.clientHeight / 2 - y * zoom,
        zoom,
      });
    },
    [flow],
  );
  React.useEffect(() => {
    const el = container.current;
    if (!el) return;
    // 侧栏展开和窄屏切换后，横向重新适配，纵向保留用户正在查看的规则。
    let previous = el.clientWidth;
    const observer = new ResizeObserver(() => {
      if (previous === el.clientWidth) return;
      previous = el.clientWidth;
      const { y, zoom } = flow.getViewport();
      center(y >= 0 ? undefined : (el.clientHeight / 2 - y) / zoom);
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, [center, flow]);
  const lookup = (index: number) => {
    if (!hits.length) return;
    const n = (index + hits.length) % hits.length;
    setCursor(n);
    center(hits[n]?.y);
  };
  const allFolded =
    w.items.length > 0 && layout.rows.every((r) => folded.has(r.id));
  return (
    <div className="flex h-full flex-col">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b bg-card px-3 py-2">
        <div className="flex min-w-0 flex-1 items-center gap-1">
          <Search className="size-4 shrink-0 text-muted-foreground" />
          <Input
            value={search}
            aria-label="搜索规则或目标"
            placeholder="搜索规则或目标"
            className="h-8 min-w-24 max-w-60 border-none bg-transparent px-1 text-label shadow-none"
            onChange={(e) => {
              setSearch(e.target.value);
              setCursor(-1);
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter") lookup(cursor + 1);
            }}
          />
          {search && (
            <>
              <span className="shrink-0 text-caption text-muted-foreground">
                {hits.length} 项
              </span>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label="上一项"
                disabled={!hits.length}
                onClick={() => lookup(cursor < 0 ? -1 : cursor - 1)}
              >
                <ArrowUp />
              </Button>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label="下一项"
                disabled={!hits.length}
                onClick={() => lookup(cursor + 1)}
              >
                <ArrowDown />
              </Button>
            </>
          )}
        </div>
        <Button
          size="sm"
          variant="ghost"
          onClick={() => {
            setFolded(new Set(allFolded ? [] : layout.rows.map((r) => r.id)));
            center();
          }}
        >
          {allFolded ? <ChevronsUpDown /> : <ChevronsDownUp />}
          {allFolded ? "全部展开" : "全部折叠"}
        </Button>
      </div>
      <div ref={container} className="relative min-h-0 flex-1 @container">
        <ReactFlow<Card>
          nodes={
            drag
              ? layout.nodes.map((node) =>
                  node.id === drag.id
                    ? { ...node, position: drag.position }
                    : node,
                )
              : layout.nodes
          }
          edges={layout.edges}
          nodeTypes={types}
          minZoom={0.3}
          maxZoom={2}
          onlyRenderVisibleElements={w.items.length > 30}
          zoomOnScroll={false}
          panOnScroll
          deleteKeyCode={null}
          elementsSelectable={false}
          onInit={() => center()}
          connectOnClick={false}
          onNodeDrag={(_, node) =>
            setDrag({ id: node.id, position: { x: 0, y: node.position.y } })
          }
          onNodeDragStop={(_, node) => {
            setDrag(undefined);
            const y = node.position.y + (node.height ?? 110) / 2;
            const nearest = layout.rows.reduce(
              (best, row, i) =>
                Math.abs(row.y - y) < Math.abs(layout.rows[best]!.y - y)
                  ? i
                  : best,
              node.data.index,
            );
            w.change(moveRule(w.items, node.data.index, nearest));
          }}
          onConnectEnd={(_, state) => {
            const from = state.fromNode && flow.getNode(state.fromNode.id);
            if (w.saving || from?.data.kind !== "rule") return;
            const rule = w.items[from.data.index]!;
            const target = state.toNode
              ? flow.getNode(state.toNode.id)?.data.target
              : undefined;
            onEdit(rule, rule.targets?.length ?? 0, newTarget(target));
          }}
        >
          <Background gap={22} size={1.2} color="var(--input)" />
        </ReactFlow>
        {!w.items.length && (
          <Button
            variant="outline"
            className="absolute top-64 left-1/2 -translate-x-1/2"
            onClick={() => onEdit()}
          >
            <Plus />
            添加第一条规则
          </Button>
        )}
        <div className="absolute bottom-3 left-3 flex gap-1 rounded-lg border bg-card p-1 shadow-xs">
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label="缩小"
            onClick={() => void flow.zoomOut()}
          >
            <Minus />
          </Button>
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label="放大"
            onClick={() => void flow.zoomIn()}
          >
            <Plus />
          </Button>
          <Button
            variant="ghost"
            size="icon-sm"
            title="自动布局并回到起点"
            aria-label="自动布局"
            onClick={() => center()}
          >
            <Maximize />
          </Button>
        </div>
        <span className="pointer-events-none absolute right-4 bottom-6 hidden rounded bg-card/95 px-2 py-1 text-caption text-muted-foreground @min-[75rem]:block">
          拖动左侧手柄排序，向右拉出连线添加目标
        </span>
      </div>
    </div>
  );
}
export default function RouteCanvas(props: WorkspaceProps) {
  return (
    <ReactFlowProvider>
      <Board {...props} />
    </ReactFlowProvider>
  );
}
