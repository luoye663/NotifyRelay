import { act, renderHook } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import type { Channel } from "@/api/channels";
import { routeAPI, type RouteSet } from "@/api/routes";
import type { MessageTemplate } from "@/api/templates";
import { channelNode, newTarget, fromSet, toSet } from "./route-layout";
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
  act(() => result.current.enter());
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
      channels: { ops: { x: 10, y: 20 } },
    },
  };
  const { result } = renderHook(() => useRouteSet(base, vi.fn()));
  act(() => result.current.enter());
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
    channels: { ops: { x: 80, y: 640 } },
  });
});
