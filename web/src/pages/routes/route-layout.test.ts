import { act, renderHook } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import type { Channel } from "@/api/channels";
import { routeAPI, type RouteSet } from "@/api/routes";
import type { MessageTemplate } from "@/api/templates";
import { graph } from "./route-graph";
import {
  channelNode,
  connect,
  copyChannel,
  fromSet,
  newTarget,
  nodeHeight,
  placeNodes,
  reconcile,
  reconnect,
  removeSelection,
  toSet,
} from "./route-layout";
import { moveRule, useRouteSet } from "./use-route-set";

const ch = { id: "ops", provider_type: "fake" } as Channel;
const custom = {
  id: "custom",
  provider_type: "fake",
  enabled: true,
  is_builtin: false,
  created_at: "2025-01-01",
} as MessageTemplate;

it("新连线只使用同平台的有效模板，普通平台优先内置，Fake 文本兜底", () => {
  const fallback = { ...custom, id: "builtin.fake.text", is_builtin: true };
  const mail = {
    ...custom,
    id: "smtp-default",
    provider_type: "smtp",
    is_builtin: true,
  };
  const templates = [
    fallback,
    mail,
    { ...custom, id: "off", enabled: false },
    { ...custom, id: "old", archived_at: "2025-02-01" },
  ];
  expect(newTarget(ch, templates).template_id).toBe(fallback.id);
  expect(newTarget(ch, [...templates, custom]).template_id).toBe(custom.id);
  expect(
    newTarget({ ...ch, provider_type: "smtp" }, [
      { ...custom, provider_type: "smtp" },
      mail,
    ]).template_id,
  ).toBe(mail.id);
});

it("缺少可用模板时保留待配置连线并阻止发布", async () => {
  const apply = vi.spyOn(routeAPI, "apply");
  const { result } = renderHook(() =>
    useRouteSet({ version: "v1", items: [] }, vi.fn()),
  );
  act(() => {
    result.current.addRule();
  });
  const target = newTarget(ch, [{ ...custom, enabled: false }]);
  expect(target.template_id).toBe("");
  act(() =>
    result.current.edit(0, { ...result.current.items[0], targets: [target] }),
  );
  expect(result.current.pending).toBe(0);
  await act(() => result.current.save());
  expect(apply).not.toHaveBeenCalled();
  apply.mockRestore();
});

it("移动多个节点只记录一步，调序保留各自坐标和独立通道", () => {
  const rule = {
    name: "r",
    priority: 10,
    match: {},
    enabled: false,
    stop_on_match: false,
    targets: [],
  };
  const base: RouteSet = {
    version: "v1",
    items: [
      { ...rule, id: "one" },
      { ...rule, id: "two", priority: 20 },
    ],
    layout: {
      rules: [{ x: 1, y: 2 }, null],
      channel_nodes: { ops: { channel_id: "ops", x: 10, y: 20 } },
      target_nodes: [[], []],
    },
  };
  const { result } = renderHook(() => useRouteSet(base, vi.fn()));
  const initial = fromSet(base);
  const moved = {
    ...initial.positions,
    one: { x: -77, y: 360 },
    [channelNode("ops")]: { x: 80, y: 640 },
  };
  act(() => result.current.change(result.current.items, moved));
  expect(result.current.items).toEqual(base.items);
  act(() => result.current.undo());
  expect(result.current.positions).toEqual(initial.positions);
  act(() => result.current.redo());
  act(() => result.current.change(moveRule(result.current.items, 0, 1)));
  expect(toSet(base, result.current).layout).toEqual({
    rules: [initial.positions.two, moved.one],
    channel_nodes: { ops: { channel_id: "ops", x: 80, y: 640 } },
    target_nodes: [[], []],
  });
});

const target = newTarget(ch, [custom]);
const routes: RouteSet = {
  version: "v1",
  items: ["one", "two", "three"].map((id, i) => ({
    id,
    name: id,
    priority: 10 * (i + 1),
    match: {},
    enabled: true,
    stop_on_match: false,
    targets:
      i === 0
        ? [
            { ...target, id: "alert" },
            { ...target, id: "summary", template_id: "summary" },
            { ...target, id: "mail", channel_id: "mail" },
          ]
        : [{ ...target, id }],
  })),
};

it("框选和布局变更清除模拟样式，保留真实的停用与归档状态", async () => {
  const base = {
    ...routes,
    items: routes.items.map((rule) => ({
      ...rule,
      enabled: rule.id !== "three",
    })),
  };
  const preview = vi.spyOn(routeAPI, "previewSet").mockResolvedValue({
    current: { rules: [], targets: [] },
    draft: {
      rules: [
        { status: "matched", targets: [{ status: "selected" }] },
        { status: "missed" },
        { status: "disabled" },
      ],
      targets: [target],
    },
  });
  const { result } = renderHook(() => useRouteSet(base, vi.fn()));
  const renderGraph = () =>
    graph({
      workspace: result.current,
      channelsById: new Map([
        ["ops", { ...ch, enabled: true }],
        ["mail", { ...ch, id: "mail", archived_at: "2026-12-01" }],
      ]),
      templates: [custom],
      scope: { current: null },
      onRefresh: vi.fn(),
    });
  const initial = renderGraph();
  const simulate = async () => {
    act(() => result.current.select("trial"));
    await act(() => result.current.simulation.run({}));
  };
  await simulate();
  expect(renderGraph().nodes.find((n) => n.id === "two")?.data.muted).toBe(
    true,
  );
  expect(renderGraph().edges[0].data?.active).toBe(true);
  act(() => result.current.selectNodes([{ id: "two", selected: true }]));
  const restored = renderGraph();
  expect(restored.nodes.map((n) => n.data)).toEqual(
    initial.nodes.map((n) => n.data),
  );
  expect(
    restored.nodes.filter((n) => n.data.muted).map((n) => n.data.status),
  ).toEqual(["已停用", "已归档"]);
  expect(restored.edges[0].data?.active).toBe(false);
  expect(result.current.canUndo).toBe(false);

  await simulate();
  act(() =>
    result.current.change(result.current.items, {
      ...result.current.positions,
      one: { x: 150, y: 50 },
    }),
  );
  expect(result.current.simulation.result).toBeUndefined();
  await simulate();
  act(() => result.current.undo());
  expect(result.current.simulation.result).toBeUndefined();
  expect(result.current.canRedo).toBe(true);
  preview.mockRestore();
});

it("默认按规则分配通道节点，同一规则的多个模板共用一个节点，组间留足空间", () => {
  const draft = fromSet(routes);
  const { bindings: b, positions: p } = draft;
  expect(b.alert).toBe(b.summary);
  expect(new Set([b.alert, b.mail, b.two, b.three]).size).toBe(4);
  expect(p.one.y).toBe((p[b.alert].y + p[b.mail].y) / 2);
  expect(p[b.mail].y + nodeHeight).toBeLessThan(p[b.two].y);
  expect(p.two.y).toBe(p[b.two].y);
  expect(p.three.y).toBe(p[b.three].y);
  expect(fromSet(toSet(routes, draft))).toEqual(draft);
});

it("同一规则的单条连线可改接同通道节点，调序和列表编辑后保留终点，移除只断开该节点", () => {
  const draft = fromSet(routes);
  const summary = draft.items[0].targets![1];
  expect(reconnect(draft, summary, draft.bindings.mail)).toBe(draft);
  const copy = copyChannel(draft, draft.bindings.alert);
  const linked = reconnect(copy.next, summary, copy.id);
  expect(linked.items).toBe(draft.items);
  const reordered = moveRule(linked.items, 0, 2);
  reordered[2].targets = [
    { ...summary, delivery_priority: 99 },
    ...reordered[2].targets!.slice(0, 1),
  ];
  const edited = reconcile({ ...linked, items: reordered });
  expect(edited.bindings.summary).toBe(copy.id);
  expect(edited.bindings.alert).toBe(draft.bindings.alert);
  const arranged = { ...edited, positions: placeNodes(edited, true) };
  const restored = fromSet(toSet(routes, arranged));
  expect(restored).toEqual(arranged);
  const { next: removed } = removeSelection(restored, new Set([copy.id]))!;
  expect(removed.items.map((r) => r.targets?.map((t) => t.id))).toEqual([
    ["two"],
    ["three"],
    ["alert"],
  ]);
  expect(removed.instances).toEqual(draft.instances);
  expect(removed.bindings).not.toHaveProperty("summary");
});

it("混选规则与共享节点按目标断线，一步撤销恢复投递、绑定和位置", () => {
  const { result } = renderHook(() => useRouteSet(routes, vi.fn()));
  const draft = result.current.draft;
  const shared = draft.bindings.alert;
  const linked = reconnect(draft, draft.items[1].targets![0], shared);
  act(() => result.current.commit(linked));
  act(() => result.current.select("one"));
  act(() => result.current.selectNodes([{ id: shared, selected: true }]));
  expect(result.current.focus).toBeUndefined();
  const removal = removeSelection(linked, result.current.selection)!;
  expect(removal.links).toBe(4);
  expect(removal.channels).toEqual([shared]);
  expect(removal.rules).toEqual([linked.items[0]]);
  act(() => result.current.commit(removal.next));
  const next = result.current.draft;
  expect(next.items).toEqual([
    { ...linked.items[1], targets: [] },
    linked.items[2],
  ]);
  expect(next.bindings).toEqual({ three: draft.bindings.three });
  expect(next.positions[draft.bindings.mail]).toEqual(
    draft.positions[draft.bindings.mail],
  );
  expect(next.positions[shared]).toBeUndefined();
  expect(next.positions.one).toBeUndefined();
  expect(toSet(routes, next).deleted_ids).toEqual(["one"]);
  act(() => result.current.undo());
  expect(result.current.draft).toEqual(linked);
  act(() => result.current.redo());
  expect(result.current.draft).toEqual(next);
  expect(result.current.selection.size).toBe(0);
});

it("新增连线直接绑定指定实例，临时目标 ID 不随草稿提交", () => {
  const draft = fromSet(routes);
  const { next } = connect(draft, draft.items[1], draft.bindings.three, target);
  const saved = toSet(routes, next);
  expect(saved.items[1].targets![1]).toEqual(target);
  const rows = saved.layout!.target_nodes;
  expect(rows[1][1]).toBe(rows[2][0]);
  expect(rows[1][0]).not.toBe(rows[1][1]);
});

it("按面板展开后的可用区域确定落点，撤销和重做只需一步", () => {
  const { result } = renderHook(() => useRouteSet(routes, vi.fn()));
  const original = result.current.positions;
  let id = "";
  act(() => {
    id = result.current.addRule().id;
  });
  const point = { x: -300, y: 1220 };
  act(() => result.current.placeNewNode(id, point));
  expect(result.current.positions).toEqual({ ...original, [id]: point });
  act(() => result.current.undo());
  expect(result.current.canUndo).toBe(false);
  expect(result.current.positions).toEqual(original);
  act(() => result.current.redo());
  expect(result.current.positions[id]).toEqual(point);
});
