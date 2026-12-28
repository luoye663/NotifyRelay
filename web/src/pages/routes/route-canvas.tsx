import * as React from "react";
import {
  Background,
  ReactFlow,
  ReactFlowProvider,
  useReactFlow,
  type NodeChange,
  type XYPosition,
} from "@xyflow/react";
import "@xyflow/react/dist/style.css";
import {
  LayoutGrid,
  Maximize,
  Minus,
  PanelLeft,
  Plus,
  Split,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import type { WorkspaceProps } from "./route-workspace";
import { Library } from "./route-library";
import { ChannelPicker, componentType } from "./channel-picker";
import { useChannelIndex } from "./use-channel-index";
import type { ListHandle } from "./virtual-list";
import { Inspector } from "./route-inspector";
import { graph, type Card, type Delivery } from "./route-graph";
import {
  addChannel,
  copyChannel,
  connect,
  reconnect,
  splitChannel,
  channelWidth,
  columnGap,
  edgeID,
  isChannel,
  newTarget,
  nodeHeight,
  placeNodes,
  ruleWidth,
  type Positions,
} from "./route-layout";

import { CardNode, DeliveryEdge } from "./route-elements";

const nodeTypes = { card: React.memo(CardNode) };
const edgeTypes = { delivery: React.memo(DeliveryEdge) };

function Board(props: WorkspaceProps) {
  const { workspace: w, channelsById, templates } = props;
  const flow = useReactFlow<Card, Delivery>();
  const reconnecting = React.useRef<string | undefined>(undefined);
  const container = React.useRef<HTMLDivElement>(null);
  const orderList = React.useRef<ListHandle>(null);
  const [library, setLibrary] = React.useState(
    () => !window.matchMedia("(max-width: 767px)").matches,
  );
  const [drag, setDrag] = React.useState<Positions>({});
  const [selection, setSelection] = React.useState(new Set<string>());
  const [menu, setMenu] = React.useState<{
    left: number;
    top: number;
    point: XYPosition;
  }>();
  const layout = React.useMemo(() => graph(props), [props]);
  const positions = w.positions;
  const nodes = layout.nodes.map((node) => ({
    ...node,
    selected: selection.has(node.id),
    position: drag[node.id] ?? node.position,
  }));
  function changeNodes(changes: NodeChange<Card>[]) {
    if (changes.some((c) => c.type === "select")) {
      setSelection((old) => {
        const ids = new Set(old);
        for (const c of changes)
          if (c.type === "select") {
            if (c.selected) ids.add(c.id);
            else ids.delete(c.id);
          }
        return ids;
      });
    }
    // React Flow 一次给出整组选中节点的位置。拖动途中只更新视图，松手才计入撤销历史。
    const moved: Positions = {};
    let dragging = false;
    for (const c of changes)
      if (c.type === "position" && c.position) {
        moved[c.id] = c.position;
        dragging ||= !!c.dragging;
      }
    if (!Object.keys(moved).length) return;
    if (dragging) setDrag(moved);
    else {
      setDrag({});
      if (
        Object.entries(moved).some(
          ([id, p]) => p.x !== positions[id]?.x || p.y !== positions[id]?.y,
        )
      )
        w.change(w.items, { ...positions, ...moved });
    }
  }
  const fit = React.useCallback(
    (coords: Positions, focus?: string, keepY = false) => {
      const el = container.current;
      if (!el) return;
      const all = Object.entries(coords);
      const left = all.length ? Math.min(...all.map(([, p]) => p.x)) : 0;
      const top = all.length ? Math.min(...all.map(([, p]) => p.y)) : 0;
      const right = all.length
        ? Math.max(
            ...all.map(
              ([id, p]) => p.x + (isChannel(id) ? channelWidth : ruleWidth),
            ),
          )
        : columnGap + channelWidth;
      const bottom = all.length
        ? Math.max(...all.map(([, p]) => p.y + nodeHeight))
        : nodeHeight;
      // 短图尽量完整显示。高度不足时保留可读字号，长图按规则定位或滚动查看。
      const width = Math.max(right - left, columnGap + channelWidth);
      const heightZoom = (el.clientHeight - 110) / (bottom - top);
      const zoom = Math.min(
        1.06,
        Math.max(0.32, (el.clientWidth - 56) / width),
        Math.max(0.8, heightZoom),
      );
      const point = focus ? coords[focus] : undefined;
      const x = (el.clientWidth - width * zoom) / 2 - left * zoom;
      const current = flow.getViewport();
      const y =
        zoom <= heightZoom
          ? (el.clientHeight - (bottom - top) * zoom) / 2 - top * zoom - 14
          : point
            ? el.clientHeight / 2 - (point.y + nodeHeight / 2) * zoom
            : keepY
              ? el.clientHeight / 2 -
                ((el.clientHeight / 2 - current.y) / current.zoom) * zoom
              : 64 - top * zoom;
      void flow.setViewport({
        x:
          point && width * zoom > el.clientWidth
            ? el.clientWidth / 2 - (point.x + ruleWidth / 2) * zoom
            : x,
        y,
        zoom,
      });
    },
    [flow],
  );
  const lastSize = React.useRef({ width: 0, height: 0 });
  React.useEffect(() => {
    const el = container.current!;

    const observer = new ResizeObserver(() => {
      const { width, height } = lastSize.current;
      if (height && height !== el.clientHeight) {
        // 属性面板移到下方时，重新居中长图的选中节点，避免被面板覆盖。
        fit(positions, w.focus, true);
      } else if (width && width !== el.clientWidth) {
        // 变更侧栏宽度时保留拖放点和长图的纵向视野。
        const current = flow.getViewport();
        const visible = Object.entries(positions).every(([id, p]) => {
          const left = p.x * current.zoom + current.x;
          return (
            left >= 10 &&
            left + (isChannel(id) ? channelWidth : ruleWidth) * current.zoom <=
              el.clientWidth - 10
          );
        });
        if (!visible || el.clientWidth > width) fit(positions, w.focus, true);
      }
      lastSize.current = { width: el.clientWidth, height: el.clientHeight };
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, [fit, flow, positions, w.focus]);
  function locate(id: string) {
    w.select(id);
    setSelection(new Set([id]));
    fit(positions, id);
  }
  function insert(
    { next, id }: ReturnType<typeof addChannel>,
    center: boolean,
  ) {
    w.commit(next);
    w.select(id);
    setSelection(new Set([id]));
    if (center) fit(next.positions, id);
  }
  function add(kind: string, point?: XYPosition) {
    setMenu(undefined);
    if (kind === "rule") {
      const { id, next } = w.addRule(point);
      if (!point) fit(next.positions, id);
      setSelection(new Set([id]));
      return;
    }
    const channel = channelsById.get(kind);
    if (!channel || channel.archived_at) return;
    insert(addChannel(w.draft, kind, point), !point);
  }
  function arrange() {
    const next = placeNodes(w.draft, true);
    if (
      Object.keys(next).some(
        (id) =>
          positions[id].x !== next[id].x || positions[id].y !== next[id].y,
      )
    )
      w.change(w.items, next);
    fit(next);
  }
  const index = useChannelIndex(channelsById);
  return (
    <div
      className="@container/board flex h-full"
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          setMenu(undefined);
          w.select(undefined);
        }
      }}
    >
      <Library
        orderList={orderList}
        open={library}
        close={() => setLibrary(false)}
        workspace={w}
        index={index}
        add={add}
        onRefresh={props.onRefresh}
        locate={locate}
      />
      <div className="@container/editor min-w-0 flex-1">
        <div className="flex h-full flex-col @min-[46rem]/editor:flex-row">
          <div
            ref={container}
            className="relative min-w-0 flex-1 @container/flow"
            onDragOver={(e) => {
              if (e.dataTransfer.types.includes(componentType)) {
                e.preventDefault();
                e.dataTransfer.dropEffect = "copy";
              }
            }}
            onDrop={(e) => {
              const kind = e.dataTransfer.getData(componentType);
              if (!kind) return;
              e.preventDefault();
              const point = flow.screenToFlowPosition({
                x: e.clientX,
                y: e.clientY,
              });
              add(kind, {
                x: point.x - (kind === "rule" ? ruleWidth : channelWidth) / 2,
                y: point.y - nodeHeight / 2,
              });
            }}
          >
            <ReactFlow<Card, Delivery>
              nodes={nodes}
              edges={layout.edges}
              nodeTypes={nodeTypes}
              edgeTypes={edgeTypes}
              onNodesChange={changeNodes}
              onInit={() => fit(positions)}
              minZoom={0.25}
              maxZoom={2}
              onlyRenderVisibleElements={nodes.length > 40}
              elevateNodesOnSelect={false}
              panOnScroll
              zoomOnScroll={false}
              deleteKeyCode={null}
              multiSelectionKeyCode={["Control", "Meta"]}
              onPaneClick={() => {
                w.select(undefined);
                setMenu(undefined);
              }}
              onNodeClick={(e, n) => {
                setMenu(undefined);
                if (e.ctrlKey || e.metaKey || e.shiftKey) return;
                // 列表可能已经滚走，重复点击同一个选中节点也要重新定位。
                if (n.data.index !== undefined)
                  orderList.current?.reveal(n.data.index);
                w.select(n.id);
              }}
              onEdgeClick={(_, e) => {
                setMenu(undefined);
                w.select(e.id);
              }}
              onPaneContextMenu={(e) => {
                e.preventDefault();
                const box = container.current!.getBoundingClientRect();
                const point = flow.screenToFlowPosition({
                  x: e.clientX,
                  y: e.clientY,
                });
                setMenu({
                  left: Math.max(
                    0,
                    Math.min(e.clientX - box.left, box.width - 256),
                  ),
                  top: Math.max(
                    0,
                    Math.min(e.clientY - box.top, box.height - 272),
                  ),
                  point,
                });
              }}
              onConnect={({ source, target }) => {
                const rule = w.items.find((r) => r.id === source);
                const ch = channelsById.get(w.instances[target]);
                if (!rule || !ch || ch.archived_at) return;
                const { next, edge } = connect(
                  w.draft,
                  rule,
                  target,
                  newTarget(ch, templates),
                );
                w.commit(next);
                w.select(edge);
                setSelection(new Set());
                setMenu(undefined);
              }}
              edgesReconnectable={false}
              reconnectRadius={8}
              className="[&_.react-flow__edgeupdater-target]:fill-card [&_.react-flow__edgeupdater-target]:stroke-indigo-500 [&_.react-flow__edgeupdater-target]:stroke-2"
              onReconnectStart={(_, edge) => {
                reconnecting.current = w.instances[edge.target];
              }}
              onReconnectEnd={() => {
                reconnecting.current = undefined;
              }}
              isValidConnection={({ target }) =>
                !reconnecting.current ||
                w.instances[target] === reconnecting.current
              }
              onReconnect={(edge, connection) => {
                const target = w.items
                  .find((r) => r.id === edge.source)
                  ?.targets?.find((t) => edgeID(t) === edge.id);
                if (target && connection.source === edge.source)
                  w.commit(reconnect(w.draft, target, connection.target));
              }}
            >
              <Background gap={20} size={1.3} color="var(--input)" />
            </ReactFlow>
            <div className="absolute top-3 left-3 flex gap-0.5 rounded-lg border bg-card p-1 shadow-xs">
              <Button
                size="icon-sm"
                variant="ghost"
                title="切换组件库"
                aria-label="切换组件库"
                aria-pressed={library}
                onClick={() => setLibrary(!library)}
              >
                <PanelLeft />
              </Button>
              <Button
                size="sm"
                variant="ghost"
                className="h-7"
                disabled={!nodes.length}
                onClick={arrange}
              >
                <LayoutGrid />
                自动布局
              </Button>
            </div>
            {!nodes.length && (
              <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center gap-3 p-4 text-center text-sm text-muted-foreground">
                <p className="font-semibold text-foreground">从一条规则开始</p>
                <p className="max-w-64 text-xs leading-5">
                  拖入规则和通知通道，连接两侧圆点。
                  <br />
                  点击连线设置模板和投递方式。
                </p>
                <Button
                  variant="outline"
                  size="sm"
                  className="pointer-events-auto"
                  onClick={() => add("rule")}
                >
                  <Plus />
                  添加第一条规则
                </Button>
              </div>
            )}
            <div className="absolute bottom-3 left-3 flex gap-0.5 rounded-lg border bg-card p-1 shadow-xs">
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label="缩小"
                onClick={() => void flow.zoomOut()}
              >
                <Minus />
              </Button>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label="放大"
                onClick={() => void flow.zoomIn()}
              >
                <Plus />
              </Button>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label="适应画布"
                title="适应画布"
                onClick={() =>
                  void flow.fitView({ padding: 0.12, maxZoom: 1.2 })
                }
              >
                <Maximize />
              </Button>
            </div>
            <span className="pointer-events-none absolute right-4 bottom-6 hidden rounded bg-card/90 px-2 py-1 text-caption text-muted-foreground @min-[34rem]/flow:block">
              Shift 框选 · 右键添加 · 拖动圆点连线
            </span>
            {menu && (
              <div
                role="menu"
                className="absolute z-20 flex h-68 max-h-full w-64 max-w-full flex-col gap-1 rounded-lg border bg-card p-1 text-label shadow-lg"
                style={{ left: menu.left, top: menu.top }}
              >
                <Button
                  variant="ghost"
                  size="sm"
                  className="w-full justify-start text-foreground"
                  onClick={() => add("rule", menu.point)}
                >
                  <Split />
                  新建规则
                </Button>
                <ChannelPicker
                  index={index}
                  add={(id) => add(id, menu.point)}
                />
              </div>
            )}
          </div>
          <Inspector
            {...props}
            locate={locate}
            copy={(id) => insert(copyChannel(w.draft, id), true)}
            split={(id) => {
              const next = splitChannel(w.draft, id);
              w.commit(next);
              fit(next.positions, id);
            }}
          />
        </div>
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
