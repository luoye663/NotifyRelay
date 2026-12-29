import { useLocale, tr } from "@/i18n";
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
  Trash2,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import type { WorkspaceProps } from "./route-workspace";
import { Library } from "./route-library";
import { ChannelPicker, componentType } from "./channel-picker";
import { useChannelIndex } from "./use-channel-index";
import { useCanvasCommands } from "./use-canvas-commands";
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
import { placementInView, revealNode } from "./route-viewport";

const nodeTypes = { card: React.memo(CardNode) };
const edgeTypes = { delivery: React.memo(DeliveryEdge) };

function Board(props: WorkspaceProps) {
  useLocale();
  const { workspace: w, channelsById, templates } = props;
  const flow = useReactFlow<Card, Delivery>();
  const reconnecting = React.useRef<string | undefined>(undefined);
  const container = React.useRef<HTMLDivElement>(null);
  const orderList = React.useRef<ListHandle>(null);
  const [library, setLibrary] = React.useState(
    () => !window.matchMedia("(max-width: 767px)").matches,
  );
  const [drag, setDrag] = React.useState<Positions>({});
  const [selecting, setSelecting] = React.useState(false);
  const [menu, setMenu] = React.useState<{
    left: number;
    top: number;
    point: XYPosition;
  }>();
  const remove = useCanvasCommands(props, menu && (() => setMenu(undefined)));
  const layout = React.useMemo(() => graph(props), [props]);
  const positions = w.positions;
  const nodes = layout.nodes.map((node) => ({
    ...node,
    position: drag[node.id] ?? node.position,
  }));
  function changeNodes(changes: NodeChange<Card>[]) {
    const selected = changes.filter((c) => c.type === "select");
    if (selected.length) w.selectNodes(selected);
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
  // 首次进入或点击「自动布局」时，根据整张图计算视野。
  function fit(coords: Positions) {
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
    // 短图尽量完整显示，长图从顶部开始并保留可读字号。
    const width = Math.max(right - left, columnGap + channelWidth);
    const heightZoom = (el.clientHeight - 110) / (bottom - top);
    const zoom = Math.min(
      1.06,
      Math.max(0.32, (el.clientWidth - 56) / width),
      Math.max(0.8, heightZoom),
    );
    void flow.setViewport({
      x: (el.clientWidth - width * zoom) / 2 - left * zoom,
      y:
        zoom <= heightZoom
          ? (el.clientHeight - (bottom - top) * zoom) / 2 - top * zoom - 14
          : 64 - top * zoom,
      zoom,
    });
  }

  // 等本次选择引起的属性面板开合完成后再测量。普通点击和尺寸变化不触发定位。
  const pending = React.useRef<
    | { kind: "locate"; id: string }
    | { kind: "place"; id: string; preferred?: XYPosition }
  >(undefined);
  React.useLayoutEffect(() => {
    const action = pending.current;
    if (!action) return;
    pending.current = undefined;
    const el = container.current;
    const { id } = action;
    if (!el?.clientWidth || !el.clientHeight || !positions[id]) return;
    const view = {
      ...flow.getViewport(),
      width: el.clientWidth,
      height: el.clientHeight,
    };
    if (action.kind === "place") {
      w.placeNewNode(
        id,
        placementInView(view, positions, id, action.preferred),
      );
    } else {
      const next = revealNode(view, id, positions[id]);
      if (next) void flow.setViewport(next);
    }
  });

  function locate(id: string) {
    pending.current = { kind: "locate", id };
    w.select(id);
  }
  function insert(
    { next, id }: ReturnType<typeof addChannel>,
    place: boolean,
    preferred?: XYPosition,
  ) {
    if (place) pending.current = { kind: "place", id, preferred };
    w.commit(next);
    w.select(id);
  }
  function add(kind: string, point?: XYPosition) {
    setMenu(undefined);
    if (kind === "rule") {
      const { id } = w.addRule(point);
      if (!point) pending.current = { kind: "place", id };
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
      onPointerDownCapture={(e) => {
        if (menu && !(e.target as Element).closest('[role="menu"]'))
          setMenu(undefined);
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
              onSelectionStart={() => {
                setSelecting(true);
                w.select();
              }}
              onSelectionEnd={() => setSelecting(false)}
              onInit={() => fit(positions)}
              minZoom={0.25}
              maxZoom={2}
              onlyRenderVisibleElements={nodes.length > 40}
              autoPanOnNodeFocus={false}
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
                title={tr("routes.toggleLibrary")}
                aria-label={tr("routes.toggleLibrary")}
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
                {tr("routes.autoLayout")}
              </Button>
            </div>
            {w.selection.size > 1 && (
              <div className="absolute top-14 right-3 flex max-w-[calc(100%-1.5rem)] flex-wrap items-center justify-end gap-1 rounded-lg border bg-card p-1 shadow-xs @min-[30rem]/flow:top-3">
                <span className="px-2 text-xs tabular-nums" role="status">
                  {tr("routes.selected")} {w.selection.size}{" "}
                  {tr("routes.nodes")}
                </span>
                <Button
                  size="sm"
                  variant="destructive-outline"
                  className="h-7"
                  title={tr("routes.deleteSelectionDel")}
                  onClick={remove}
                >
                  <Trash2 />
                  {tr("routes.deleteSelection")}
                </Button>
                <Button
                  size="sm"
                  variant="ghost"
                  className="h-7"
                  title={tr("routes.deselectEsc")}
                  onClick={() => w.select()}
                >
                  {tr("routes.deselect")}
                </Button>
              </div>
            )}
            {!nodes.length && (
              <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center gap-3 p-4 text-center text-sm text-muted-foreground">
                <p className="font-semibold text-foreground">
                  {tr("routes.startWithARule")}
                </p>
                <p className="max-w-64 text-xs leading-5">
                  {tr("routes.dragRulesAndChannelsOntoThe")}
                  <br />
                  {tr("routes.clickAConnectionToSetIts")}
                </p>
                <Button
                  variant="outline"
                  size="sm"
                  className="pointer-events-auto"
                  onClick={() => add("rule")}
                >
                  <Plus />
                  {tr("routes.addFirstRule")}
                </Button>
              </div>
            )}
            <div className="absolute bottom-3 left-3 flex gap-0.5 rounded-lg border bg-card p-1 shadow-xs">
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label={tr("routes.zoomOut")}
                onClick={() => void flow.zoomOut()}
              >
                <Minus />
              </Button>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label={tr("routes.zoomIn")}
                onClick={() => void flow.zoomIn()}
              >
                <Plus />
              </Button>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label={tr("routes.fitToView")}
                title={tr("routes.fitToView")}
                onClick={() =>
                  void flow.fitView({ padding: 0.12, maxZoom: 1.2 })
                }
              >
                <Maximize />
              </Button>
            </div>
            <span className="pointer-events-none absolute right-4 bottom-6 hidden rounded bg-card/90 px-2 py-1 text-caption text-muted-foreground @min-[38rem]/flow:block">
              {tr("routes.shiftToBoxSelectCtrlTo")}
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
                  {tr("routes.newRule")}
                </Button>
                <ChannelPicker
                  index={index}
                  add={(id) => add(id, menu.point)}
                />
              </div>
            )}
          </div>
          {/* 框选途中可能短暂只选中一个节点，等松手再展开属性，避免改变框选范围。 */}
          {!selecting && (
            <Inspector
              {...props}
              onRemove={remove}
              locate={locate}
              copy={(id) =>
                insert(copyChannel(w.draft, id), true, positions[id])
              }
              split={(id) => w.commit(splitChannel(w.draft, id))}
            />
          )}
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
