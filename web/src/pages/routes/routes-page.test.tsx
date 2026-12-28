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

async function renderRoutes(items: Route[]) {
  vi.spyOn(routeAPI, "list").mockResolvedValue({
    items,
    revision: 1,
    version: "v1",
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
    { version: "v1", items: [rule, secondRule], deleted_ids: [] },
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
  });
  expect(screen.getAllByRole("article")).toHaveLength(1);
  fireEvent.click(screen.getByRole("button", { name: "重新加载" }));
  fireEvent.click(await screen.findByRole("button", { name: "继续编辑" }));
  expect(screen.getByRole("button", { name: "保存并生效" })).toBeDisabled();
  expect(screen.getAllByRole("article")).toHaveLength(1);
});
