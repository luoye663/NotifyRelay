import { fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { APIError } from "@/api/client";
import { channelAPI, type Channel } from "@/api/channels";
import { routeAPI, type Route, type RouteTarget } from "@/api/routes";
import { templateAPI, type MessageTemplate } from "@/api/templates";
import { ConfirmProvider } from "@/contexts/confirm";
import { RoutesPage } from "./routes-page";

const channel = {
  id: "channel-system-1",
  name: "运维群",
  short_id: "ops",
  provider_type: "fake",
  enabled: true,
  archived_at: null,
} as Channel;
const channels = [
  channel,
  { ...channel, id: "channel-system-2", name: "值班群", short_id: "" },
  {
    ...channel,
    id: "channel-system-3",
    name: "旧通道",
    short_id: "",
    enabled: false,
    archived_at: "2026-12-01",
  },
];
const templates = [
  { id: "alert", name: "告警模板", enabled: true, provider_type: "fake" },
  { id: "summary", name: "汇总模板", enabled: true, provider_type: "fake" },
] as MessageTemplate[];
const target: RouteTarget = {
  channel_id: channels[0].id,
  template_id: "alert",
  delivery_mode: "immediate",
  delivery_priority: 0,
  enabled: true,
};
const rule: Route = {
  id: "ops",
  name: "生产告警",
  enabled: true,
  priority: 10,
  stop_on_match: false,
  match: {},
  targets: [target],
};

async function renderRoutes(items: Route[], shared = false) {
  vi.spyOn(routeAPI, "list").mockResolvedValue({
    items,
    revision: 1,
    version: "v1",
    layout: {
      rules: items.map((_, i) => ({ x: i * 5, y: i * 100 })),
      channel_nodes: shared
        ? { shared: { channel_id: channel.id, x: 450, y: 0 } }
        : {},
      target_nodes: items.map((r) =>
        (r.targets ?? []).map((t) =>
          shared && t.channel_id === channel.id ? "shared" : "",
        ),
      ),
    },
  });
  vi.spyOn(channelAPI, "list").mockResolvedValue(channels);
  vi.spyOn(templateAPI, "list").mockResolvedValue(templates);
  render(
    <ConfirmProvider>
      <RoutesPage />
    </ConfirmProvider>,
  );
  return screen.findAllByRole("article");
}

afterEach(() => vi.restoreAllMocks());

it("按规则独立展开和收起目标，保留同一通道的不同模板与停用状态", async () => {
  const targets: RouteTarget[] = [
    target,
    { ...target, template_id: "summary", delivery_mode: "digest" },
    { ...target, channel_id: channels[2].id, enabled: false },
    { ...target, channel_id: channels[1].id },
  ];
  const [first, second, third] = await renderRoutes([
    { ...rule, targets },
    { ...rule, id: "other", targets },
    { ...rule, id: "three", targets: targets.slice(0, 3) },
  ]);
  const rows = within(first).getAllByRole("listitem");
  expect(first).toHaveTextContent("投递目标 (4)");
  expect(rows).toHaveLength(3);
  expect(rows[0]).toHaveTextContent("运维群 · 告警模板 · 即时");
  expect(rows[1]).toHaveTextContent("运维群 · 汇总模板 · 摘要");
  expect(rows[2]).toHaveTextContent("旧通道 · 告警模板 · 即时（已停用）");
  expect(within(third).queryByRole("button", { name: /展开/ })).toBeNull();

  const toggle = within(first).getByRole("button", { name: "展开其余 1 个" });
  fireEvent.click(toggle);
  expect(toggle).toHaveAttribute("aria-expanded", "true");
  expect(first).toHaveTextContent("值班群 · 告警模板 · 即时");
  expect(second).not.toHaveTextContent("值班群");
  fireEvent.click(within(first).getByRole("button", { name: "收起" }));
  expect(first).not.toHaveTextContent("值班群");
});

it("按组展示匹配条件，并区分无目标与找不到通道或模板的情况", async () => {
  const [filtered, fallback] = await renderRoutes([
    {
      ...rule,
      match: {
        all: [{ field: "level", op: "in", value: ["error", "critical"] }],
        any: [{ field: "metadata.team", op: "exists" }],
        none: [{ field: "source", op: "eq", value: "test" }],
      },
      targets: [
        {
          ...target,
          channel_id: "missing-channel",
          template_id: "missing-template",
        },
      ],
    },
    { ...rule, id: "empty", targets: null },
  ]);
  expect(filtered).toHaveTextContent("全部满足级别 属于任一值 error, critical");
  expect(filtered).toHaveTextContent("任一满足元数据 metadata.team 字段存在");
  expect(filtered).toHaveTextContent("均不满足来源 等于 test");
  expect(filtered).toHaveTextContent("未知通道 · 未知模板 · 即时");
  expect(filtered).not.toHaveTextContent("missing-");
  expect(fallback).toHaveTextContent("匹配所有消息");
  expect(fallback).toHaveTextContent("未添加投递目标");
});

it("编辑时只展示通道名称、可选短 ID 和归档标记，保存仍使用系统 ID", async () => {
  const update = vi.spyOn(routeAPI, "update").mockResolvedValue(rule);
  await renderRoutes([rule]);
  fireEvent.click(screen.getByRole("button", { name: "编辑" }));
  const picker = screen.getByRole("combobox", { name: /通知通道/ });
  expect(picker).toHaveDisplayValue("运维群 · ops");
  expect(
    within(picker).getByRole("option", { name: "旧通道（已归档）" }),
  ).toHaveValue(channels[2].id);
  expect(picker).not.toHaveTextContent("channel-system-");
  fireEvent.change(picker, { target: { value: channels[1].id } });
  expect(picker).toHaveDisplayValue("值班群");
  fireEvent.click(screen.getByRole("button", { name: "保存路由" }));
  await screen.findByRole("article");
  expect(update).toHaveBeenCalledWith(
    rule.id,
    expect.objectContaining({
      targets: [{ ...target, channel_id: channels[1].id }],
    }),
  );
});

it("全局路由试算仅在提交有效消息时执行，修改输入后清除旧结果", async () => {
  const test = vi.spyOn(routeAPI, "testMatch").mockResolvedValue({
    rules: [
      {
        rule_id: "ops",
        name: rule.name,
        matched: true,
        conditions: [{ field: "source", op: "eq", matched: true }],
      },
    ],
    matched_ids: ["ops"],
    targets: [target],
  });
  await renderRoutes([{ ...rule, stop_on_match: true }]);
  fireEvent.click(screen.getByRole("button", { name: "路由试算" }));
  const dialog = within(screen.getByRole("dialog"));
  const input = dialog.getByLabelText("测试消息 JSON");
  const submit = dialog.getByText("开始试算");
  fireEvent.change(input, { target: { value: "[]" } });
  fireEvent.click(submit);
  expect(test).not.toHaveBeenCalled();
  fireEvent.change(input, { target: { value: '{"source":"ci"}' } });
  fireEvent.click(submit);
  expect(await dialog.findByText("命中后停止匹配")).toBeVisible();
  expect(dialog.getByText("运维群 · 告警模板 · 即时")).toBeVisible();
  expect(test.mock.calls[0][0]).toEqual({ source: "ci" });
  fireEvent.change(input, { target: { value: "{}" } });
  expect(dialog.queryByText("命中后停止匹配")).toBeNull();
});

it("返回列表时允许继续编辑未保存的路由", async () => {
  await renderRoutes([rule]);
  fireEvent.click(screen.getByRole("button", { name: "编辑" }));
  const name = screen.getByDisplayValue(rule.name);
  fireEvent.change(name, { target: { value: "尚未保存" } });
  fireEvent.click(screen.getByRole("button", { name: "返回列表" }));
  fireEvent.click(await screen.findByRole("button", { name: "继续编辑" }));
  expect(name).toHaveValue("尚未保存");
  fireEvent.click(screen.getByRole("button", { name: "返回列表" }));
  fireEvent.click(await screen.findByRole("button", { name: "放弃修改" }));
  expect(await screen.findByRole("article")).toHaveTextContent(rule.name);
});

const secondRule: Route = {
  ...rule,
  id: "two",
  name: "归档通知",
  priority: 20,
  targets: [{ ...target, channel_id: channels[1].id }],
};
async function openWorkspace() {
  await renderRoutes([rule, secondRule]);
  fireEvent.click(screen.getByRole("button", { name: "通知编排" }));
  fireEvent.click(screen.getByRole("button", { name: "列表" }));
}

it("编排内调序和编辑共用草稿，撤销重做后整组保存", async () => {
  const apply = vi
    .spyOn(routeAPI, "apply")
    .mockImplementation(async (value) => ({ ...value, version: "v2" }));
  const reorder = vi.spyOn(routeAPI, "reorder");
  const update = vi.spyOn(routeAPI, "update");
  await openWorkspace();
  fireEvent.click(screen.getAllByRole("button", { name: "下移" })[0]);
  fireEvent.click(screen.getAllByRole("button", { name: "编辑" })[0]);
  const drawer = within(await screen.findByRole("dialog"));
  fireEvent.change(drawer.getByLabelText(/路由名称/), {
    target: { value: "新归档通知" },
  });
  fireEvent.click(drawer.getByRole("button", { name: "更新草稿" }));
  expect(screen.getAllByRole("article")[0]).toHaveTextContent("新归档通知");
  fireEvent.click(screen.getByRole("button", { name: "撤销" }));
  expect(screen.getAllByRole("article")[0]).not.toHaveTextContent("新归档通知");
  fireEvent.click(screen.getByRole("button", { name: "重做" }));
  expect(reorder).not.toHaveBeenCalled();
  expect(update).not.toHaveBeenCalled();
  expect(apply).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "保存并生效" }));
  expect(apply).toHaveBeenCalledWith({
    version: "v1",
    deleted_ids: [],
    layout: {
      rules: [
        { x: 5, y: 100 },
        { x: 0, y: 0 },
      ],
      channel_nodes: expect.any(Object),
      target_nodes: expect.any(Array),
    },
    items: [
      expect.objectContaining({ id: "two", priority: 10, name: "新归档通知" }),
      expect.objectContaining({ id: "ops", priority: 20 }),
    ],
  });
  expect(
    await screen.findByRole("button", { name: "保存并生效" }),
  ).toBeDisabled();
  expect(screen.queryByText("未保存")).toBeNull();
});

it("整组试算展示去重和跳过原因，修改输入后失效，不发送通知", async () => {
  const apply = vi.spyOn(routeAPI, "apply");
  const test = vi.spyOn(routeAPI, "previewSet").mockResolvedValue({
    current: { rules: [], targets: secondRule.targets! },
    draft: {
      rules: [
        {
          status: "matched",
          stop: true,
          targets: [{ status: "duplicate", first_rule: 1 }],
        },
        { status: "skipped", stopped_by: 1 },
      ],
      targets: [target],
    },
  });
  await openWorkspace();
  fireEvent.click(screen.getByRole("button", { name: "整组试算" }));
  const input = screen.getByLabelText("测试消息");
  fireEvent.change(input, { target: { value: '{"level":"critical"}' } });
  fireEvent.click(screen.getByRole("button", { name: "开始试算" }));
  expect(await screen.findByText("投递目标对比")).toBeVisible();
  expect(screen.getByText(/第 1 条命中后跳过/)).toBeInTheDocument();
  expect(screen.getByText(/与第 1 条重复/)).toBeInTheDocument();
  expect(screen.getByText("已移除")).toBeVisible();
  expect(test).toHaveBeenCalledWith(
    {
      version: "v1",
      items: [rule, secondRule],
      deleted_ids: [],
      layout: expect.any(Object),
    },
    { level: "critical" },
    expect.any(AbortSignal),
  );
  fireEvent.change(input, { target: { value: "[]" } });
  expect(screen.queryByText("投递目标对比")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "开始试算" }));
  expect(test).toHaveBeenCalledTimes(1);
  expect(apply).not.toHaveBeenCalled();
});

it("显式提交删除项，版本冲突保留草稿，放弃前需要确认", async () => {
  const apply = vi
    .spyOn(routeAPI, "apply")
    .mockRejectedValue(new APIError("过期", "", "ROUTE_VERSION_CONFLICT", 409));
  await openWorkspace();
  fireEvent.click(
    within(screen.getAllByRole("article")[0]).getByRole("button", {
      name: "删除",
    }),
  );
  fireEvent.click(
    within(await screen.findByRole("alertdialog")).getByRole("button", {
      name: "删除",
    }),
  );
  fireEvent.click(await screen.findByRole("button", { name: "保存并生效" }));
  expect(await screen.findByText(/当前草稿已保留/)).toBeVisible();
  expect(apply).toHaveBeenCalledWith({
    version: "v1",
    items: [secondRule],
    deleted_ids: ["ops"],
    layout: {
      rules: [{ x: 5, y: 100 }],
      channel_nodes: expect.objectContaining({
        n1: expect.objectContaining({ channel_id: channels[0].id }),
      }),
      target_nodes: [["n2"]],
    },
  });
  expect(screen.getAllByRole("article")).toHaveLength(1);
  fireEvent.click(screen.getByRole("button", { name: "重新加载" }));
  fireEvent.click(await screen.findByRole("button", { name: "继续编辑" }));
  expect(screen.getByRole("button", { name: "保存并生效" })).toBeDisabled();
  expect(screen.getAllByRole("article")).toHaveLength(1);
});

it("画布直接添加停用规则和独立通道，撤销重做后提交布局且不发送临时 ID", async () => {
  const apply = vi
    .spyOn(routeAPI, "apply")
    .mockImplementation(async (data) => ({
      ...data,
      version: "v2",
      items: data.items.map((r) => (r.id ? r : { ...r, id: "created" })),
    }));
  await renderRoutes([rule]);
  fireEvent.click(screen.getByRole("button", { name: "通知编排" }));
  fireEvent.click(await screen.findByRole("button", { name: "添加规则" }));
  const panel = within(screen.getByLabelText("属性面板"));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(panel.getByRole("switch", { name: "启用规则" })).not.toBeChecked();
  fireEvent.change(panel.getByLabelText("规则名称"), {
    target: { value: "服务通知" },
  });
  fireEvent.click(panel.getByRole("button", { name: "添加条件 · 全部满足" }));
  fireEvent.change(panel.getByLabelText("条件运算符"), {
    target: { value: "in" },
  });
  fireEvent.change(panel.getByLabelText("匹配值"), {
    target: { value: "ops, service" },
  });
  fireEvent.click(screen.getByRole("button", { name: "添加通道 值班群" }));
  expect(screen.getByRole("link", { name: "配置通道" })).toHaveAttribute(
    "href",
    "/channels?edit=" + channels[1].id,
  );
  fireEvent.click(screen.getByRole("button", { name: "撤销" }));
  expect(screen.queryByText("通道属性")).toBeNull();
  expect(screen.getByRole("button", { name: "添加通道 值班群" })).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "重做" }));
  fireEvent.click(screen.getByRole("button", { name: "保存并生效" }));
  const draft = apply.mock.calls[0][0];
  expect(draft.items[1]).toMatchObject({
    name: "服务通知",
    enabled: false,
    targets: [],
    match: {
      all: [{ field: "route_key", op: "in", value: ["ops", "service"] }],
    },
  });
  expect(draft.items[1]).not.toHaveProperty("id");
  expect(draft.layout?.rules).toHaveLength(2);
  expect(
    Object.values(draft.layout!.channel_nodes)
      .map((n) => n.channel_id)
      .sort(),
  ).toEqual(channels.slice(0, 2).map((c) => c.id));
  await screen.findByRole("button", { name: "添加规则" });
});

it("一条规则可用不同模板连接同一通道，删除连线只更新对应目标", async () => {
  const apply = vi
    .spyOn(routeAPI, "apply")
    .mockImplementation(async (data) => ({ ...data, version: "v2" }));
  const summary = { ...target, template_id: "summary" };
  await renderRoutes(
    [
      { ...rule, targets: [target, summary] },
      { ...secondRule, targets: [target] },
    ],
    true,
  );
  fireEvent.click(screen.getByRole("button", { name: "通知编排" }));
  fireEvent.click(
    await screen.findByRole("button", { name: "定位通道 运维群" }),
  );
  const panel = within(screen.getByLabelText("属性面板"));
  expect(panel.getByText("关联规则")).toBeVisible();
  expect(panel.getAllByText("告警模板")).toHaveLength(2);
  fireEvent.click(panel.getByText("汇总模板"));
  fireEvent.change(screen.getByLabelText("投递方式"), {
    target: { value: "digest" },
  });
  expect(screen.getByLabelText("聚合窗口（毫秒）")).toHaveValue(60000);
  fireEvent.click(screen.getByRole("button", { name: "删除连线" }));
  fireEvent.click(screen.getByRole("button", { name: "保存并生效" }));
  const draft = apply.mock.calls[0][0];
  expect(draft.items.map((r) => r.targets)).toEqual([[target], [target]]);
  expect(Object.keys(draft.layout!.channel_nodes)).toEqual(["shared"]);
  await screen.findByRole("button", { name: "添加规则" });
});

it("移除共享通道一次断开全部关联，可整体撤销且保留真实通道", async () => {
  await renderRoutes([rule, { ...secondRule, targets: [target] }], true);
  fireEvent.click(screen.getByRole("button", { name: "通知编排" }));
  fireEvent.click(
    await screen.findByRole("button", { name: "定位通道 运维群" }),
  );
  fireEvent.click(screen.getByRole("button", { name: "从画布移除" }));
  const dialog = within(await screen.findByRole("alertdialog"));
  expect(dialog.getByText(/同时断开 2 条连线/)).toBeVisible();
  fireEvent.click(dialog.getByRole("button", { name: "移除" }));
  expect(
    await screen.findByRole("button", { name: "添加通道 运维群" }),
  ).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "撤销" }));
  fireEvent.click(screen.getByRole("button", { name: "定位通道 运维群" }));
  expect(
    within(screen.getByLabelText("属性面板")).getAllByText("告警模板"),
  ).toHaveLength(2);
  expect(screen.getByRole("button", { name: "保存并生效" })).toBeDisabled();
});

it("按规则拆分可一步撤销，同一通道的各节点可依次定位并独立改接", async () => {
  const apply = vi
    .spyOn(routeAPI, "apply")
    .mockImplementation(async (data) => ({ ...data, version: "v2" }));
  const summary = {
    ...target,
    template_id: "summary",
    max_attempts_override: 6,
  };
  const items = [rule, { ...secondRule, targets: [target, summary] }];
  await renderRoutes(items, true);
  fireEvent.click(screen.getByRole("button", { name: "通知编排" }));
  const locate = await screen.findByRole("button", { name: "定位通道 运维群" });
  fireEvent.click(locate);
  fireEvent.click(screen.getByRole("button", { name: "按规则拆分" }));
  expect(locate).toHaveTextContent("2");
  fireEvent.click(screen.getByRole("button", { name: "撤销" }));
  expect(locate).toHaveTextContent("1");
  fireEvent.click(screen.getByRole("button", { name: "重做" }));
  fireEvent.click(locate);
  const panel = within(screen.getByLabelText("属性面板"));
  expect(panel.getAllByText("告警模板")).toHaveLength(1);
  fireEvent.click(panel.getByText("汇总模板"));
  expect(screen.getByLabelText("最大重试")).toHaveValue(6);
  const picker = screen.getByLabelText("连接到节点");
  fireEvent.change(picker, { target: { value: "channel:shared" } });
  fireEvent.click(screen.getByRole("button", { name: secondRule.name }));
  const links = within(screen.getByLabelText("属性面板"));
  expect(links.getByRole("button", { name: /节点 1.*告警模板/ })).toBeVisible();
  expect(links.getByRole("button", { name: /节点 2.*汇总模板/ })).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "保存并生效" }));
  const draft = apply.mock.calls[0][0];
  expect(draft.items).toEqual(items);
  const [[first], [second, third]] = draft.layout!.target_nodes;
  expect(first).toBe("shared");
  expect(second).not.toBe(first);
  expect(third).toBe(first);
  await screen.findByRole("button", { name: "添加规则" });
});
