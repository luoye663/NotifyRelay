import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { APIError } from "@/api/client";
import { channelAPI, type ChannelSummary } from "@/api/channels";
import * as providers from "@/api/providers";
import {
  routeAPI,
  type Route,
  type RouteComparison,
  type RouteTarget,
} from "@/api/routes";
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
} satisfies ChannelSummary;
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

function mountRoutes(
  items: Route[],
  shared = false,
  summaries: ChannelSummary[] = channels,
) {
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
  vi.spyOn(channelAPI, "listSummaries").mockResolvedValue(summaries);
  vi.spyOn(providers, "listProviderTypes").mockResolvedValue([
    {
      type: "fake",
      display_name: "Fake (testing only)",
    } as providers.ProviderDefinition,
  ]);
  vi.spyOn(templateAPI, "list").mockResolvedValue(templates);
  return render(
    <ConfirmProvider>
      <RoutesPage />
    </ConfirmProvider>,
  );
}

const tabKey = "notifyrelay.routes.tab";

async function renderList(items: Route[]) {
  localStorage.setItem(tabKey, "list");
  mountRoutes(items);
  return screen.findAllByRole("article");
}

function selectTab(name: string) {
  fireEvent.mouseDown(screen.getByRole("tab", { name }), { button: 0 });
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
  localStorage.removeItem(tabKey);
  localStorage.removeItem("notifyrelay.routes.library");
});

it("切换编辑规则后，旧预览即使在下一次防抖期间返回也不会显示", async () => {
  await renderList([rule, { ...rule, id: "other", name: "备用规则" }]);
  vi.useFakeTimers();
  const result = (matched: boolean) => ({
    matched_ids: matched ? ["ops"] : [],
    rules: [{ rule_id: "ops", name: rule.name, matched, conditions: [] }],
    targets: [],
  });
  let finish!: (value: ReturnType<typeof result>) => void;
  const preview = vi
    .spyOn(routeAPI, "preview")
    .mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finish = resolve;
        }),
    )
    .mockResolvedValue(result(false));
  fireEvent.click(screen.getAllByText("编辑")[0]);
  await act(async () => {
    await vi.advanceTimersByTimeAsync(350);
  });
  await act(async () => {
    fireEvent.click(screen.getByText("返回列表"));
  });
  fireEvent.click(screen.getAllByText("编辑")[1]);
  expect(preview.mock.calls[0][2]?.aborted).toBe(true);
  await act(async () => finish(result(true)));
  expect(screen.queryByText("已命中")).toBeNull();
  await act(async () => {
    await vi.advanceTimersByTimeAsync(350);
  });
  expect(screen.getByText("未命中")).toBeVisible();
  fireEvent.change(screen.getByLabelText(/路由名称/), {
    target: { value: "调整中" },
  });
  expect(screen.queryByText("未命中")).toBeNull();
});

it("按规则独立展开和收起目标，保留同一通道的不同模板与停用状态", async () => {
  const targets: RouteTarget[] = [
    target,
    { ...target, template_id: "summary", delivery_mode: "digest" },
    { ...target, channel_id: channels[2].id, enabled: false },
    { ...target, channel_id: channels[1].id },
  ];
  const [first, second, third] = await renderList([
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
  const [filtered, fallback] = await renderList([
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
  await renderList([rule]);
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

it("列表模拟路由仅在提交有效消息时执行，修改输入后清除旧结果", async () => {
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
  await renderList([
    {
      ...rule,
      stop_on_match: true,
      match: { all: [{ field: "source", op: "eq", value: "ci" }] },
    },
  ]);
  fireEvent.click(screen.getByRole("button", { name: "模拟路由" }));
  const dialog = within(screen.getByRole("dialog"));
  fireEvent.click(dialog.getByRole("button", { name: "JSON" }));
  const input = dialog.getByLabelText("模拟消息 JSON");
  const submit = dialog.getByText("开始模拟");
  fireEvent.change(input, { target: { value: "[]" } });
  fireEvent.click(submit);
  expect(test).not.toHaveBeenCalled();
  fireEvent.change(input, { target: { value: '{"source":"ci"}' } });
  fireEvent.click(submit);
  expect(await dialog.findByText("命中后停止匹配")).toBeVisible();
  expect(dialog.getByText("运维群 · 告警模板 · 即时")).toBeVisible();
  expect(test.mock.calls[0][0]).toEqual({ source: "ci" });
  expect(dialog.getByText(/来源 等于 ci/)).toBeVisible();
  expect(dialog.getByText(/实际值 ci · 符合/)).toBeVisible();
  expect(dialog.getByLabelText("模拟消息 JSON")).toBe(input);
  fireEvent.change(input, { target: { value: '{"source":"web"}' } });
  expect(dialog.getByText("消息已修改，请重新模拟")).toBeVisible();
  expect(dialog.queryByText("命中后停止匹配")).toBeNull();
  test.mockResolvedValueOnce({ rules: [], matched_ids: [], targets: [] });
  fireEvent.click(submit);
  expect(await dialog.findByText(/命中 0 条规则/)).toBeVisible();
  expect(test.mock.calls[1][0]).toEqual({ source: "web" });
  fireEvent.click(dialog.getByRole("button", { name: "关闭" }));
  fireEvent.click(screen.getByRole("button", { name: "模拟路由" }));
  expect(screen.getByLabelText("模拟消息 JSON")).toHaveValue(
    '{"source":"web"}',
  );
  expect(screen.queryByLabelText("模拟结果")).toBeNull();
});

it("返回列表时允许继续编辑未保存的路由", async () => {
  await renderList([rule]);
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
async function openWorkspace(items = [rule, secondRule], shared = false) {
  const page = mountRoutes(items, shared);
  await screen.findByRole("button", { name: "添加规则" });
  return page;
}

it("列表调序和删除直接生效，切换画布后使用最新规则", async () => {
  const apply = vi.spyOn(routeAPI, "apply");
  const reorder = vi.spyOn(routeAPI, "reorder").mockResolvedValue({});
  const remove = vi.spyOn(routeAPI, "remove").mockResolvedValue({});
  const [first] = await renderList([rule, secondRule]);
  vi.mocked(routeAPI.list)
    .mockResolvedValueOnce({
      items: [secondRule, rule],
      version: "v2",
      revision: 2,
    })
    .mockResolvedValue({ items: [secondRule], version: "v3", revision: 3 });
  fireEvent.click(within(first).getByRole("button", { name: "下移" }));
  expect(reorder).toHaveBeenCalledWith([secondRule.id, rule.id]);
  const removeButton = within(first).getByRole("button", { name: "删除" });
  await waitFor(() => expect(removeButton).toBeEnabled());
  fireEvent.click(removeButton);
  const dialog = within(await screen.findByRole("alertdialog"));
  fireEvent.click(dialog.getByRole("button", { name: "删除" }));
  expect(await screen.findByRole("article")).toHaveTextContent(secondRule.name);
  expect(remove).toHaveBeenCalledWith(rule.id);
  selectTab("可视化模式");
  expect(
    await screen.findByRole("button", { name: "01 归档通知" }),
  ).toBeVisible();
  expect(screen.queryByTitle(rule.name)).toBeNull();
  expect(apply).not.toHaveBeenCalled();
});

it("桌面默认显示可视化模式，切换到列表后重新进入仍显示列表", async () => {
  const page = await openWorkspace();
  expect(screen.getAllByRole("tab")).toHaveLength(2);
  expect(screen.getByRole("tab", { name: "可视化模式" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  expect(screen.queryByRole("button", { name: "通知编排" })).toBeNull();
  expect(screen.queryByRole("button", { name: "返回路由" })).toBeNull();
  expect(screen.queryByRole("article")).toBeNull();
  selectTab("列表模式");
  expect(screen.getAllByRole("article")).toHaveLength(2);
  expect(screen.queryByRole("button", { name: "保存并生效" })).toBeNull();
  page.unmount();
  mountRoutes([rule]);
  expect(await screen.findByRole("article")).toHaveTextContent(rule.name);
  expect(screen.getByRole("tab", { name: "列表模式" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
});

it("浏览器禁用本地存储时仍可切换，加载失败时可重试", async () => {
  const blocked = () => {
    throw new Error("禁止访问");
  };
  vi.spyOn(Storage.prototype, "getItem").mockImplementation(blocked);
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(blocked);
  await openWorkspace([rule]);
  selectTab("列表模式");
  expect(screen.getByRole("article")).toHaveTextContent(rule.name);
  vi.mocked(routeAPI.list).mockRejectedValueOnce(new Error("刷新失败"));
  selectTab("可视化模式");
  expect(await screen.findByText("刷新失败")).toBeVisible();
  expect(screen.getByRole("article")).toHaveTextContent(rule.name);
  selectTab("可视化模式");
  expect(await screen.findByRole("button", { name: "添加规则" })).toBeVisible();
});

it("手机偏好无效时显示列表，主动选择可视化后下次优先恢复画布", async () => {
  const media = window.matchMedia("(max-width: 767px)");
  vi.spyOn(window, "matchMedia").mockReturnValue({ ...media, matches: true });
  localStorage.setItem(tabKey, "invalid");
  const page = mountRoutes([rule]);
  await screen.findByRole("article");
  selectTab("可视化模式");
  await screen.findByRole("button", { name: "模拟路由" });
  page.unmount();
  mountRoutes([rule]);
  expect(await screen.findByRole("button", { name: "模拟路由" })).toBeVisible();
});

it("画布调序和编辑可撤销重做，保存并切换后列表展示发布结果", async () => {
  const apply = vi
    .spyOn(routeAPI, "apply")
    .mockImplementation(async (value) => ({ ...value, version: "v2" }));
  const reorder = vi.spyOn(routeAPI, "reorder");
  const update = vi.spyOn(routeAPI, "update");
  await openWorkspace();
  fireEvent.keyDown(screen.getByRole("button", { name: "更多操作 生产告警" }), {
    key: "Enter",
  });
  fireEvent.click(await screen.findByRole("menuitem", { name: "下移" }));
  fireEvent.click(
    within(screen.getByLabelText("组件库")).getByTitle("归档通知"),
  );
  const name = screen.getByLabelText("规则名称");
  fireEvent.change(name, { target: { value: "新归档通知" } });
  fireEvent.click(screen.getByRole("button", { name: "撤销" }));
  expect(name).toHaveValue("归档通知");
  fireEvent.click(screen.getByRole("button", { name: "重做" }));
  expect(name).toHaveValue("新归档通知");
  expect(reorder).not.toHaveBeenCalled();
  expect(update).not.toHaveBeenCalled();
  selectTab("列表模式");
  expect(apply).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "保存并切换" }));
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
  expect((await screen.findAllByRole("article"))[0]).toHaveTextContent(
    "新归档通知",
  );
  expect(localStorage.getItem(tabKey)).toBe("list");
  expect(screen.queryByText("未保存")).toBeNull();
});

it("取消切换保留修改，放弃修改只显示已生效规则，再次进入画布加载最新版本", async () => {
  const apply = vi.spyOn(routeAPI, "apply");
  await openWorkspace([rule]);
  fireEvent.click(screen.getByRole("button", { name: "添加规则" }));
  selectTab("列表模式");
  fireEvent.click(screen.getByRole("button", { name: "继续编辑" }));
  expect(screen.getByLabelText("规则名称")).toHaveValue("新规则 1");
  expect(localStorage.getItem(tabKey)).toBeNull();
  selectTab("列表模式");
  fireEvent.click(screen.getByRole("button", { name: "放弃修改" }));
  expect(screen.getByRole("article")).toHaveTextContent(rule.name);
  expect(apply).not.toHaveBeenCalled();
  vi.mocked(routeAPI.list).mockResolvedValueOnce({
    items: [{ ...rule, name: "刷新后的规则" }],
    version: "v2",
    revision: 2,
  });
  selectTab("可视化模式");
  expect(
    await screen.findByRole("button", { name: "01 刷新后的规则" }),
  ).toBeVisible();
  expect(screen.getByRole("button", { name: "撤销" })).toBeDisabled();
  expect(screen.queryByText("未保存")).toBeNull();
});

it("保存失败保留画布内容和模式偏好，未配置的连线禁止保存并切换", async () => {
  vi.spyOn(routeAPI, "apply").mockRejectedValue(new Error("写入失败"));
  await openWorkspace([rule]);
  fireEvent.click(
    within(screen.getByLabelText("组件库")).getByTitle(rule.name),
  );
  fireEvent.change(screen.getByLabelText("规则名称"), {
    target: { value: "保留修改" },
  });
  selectTab("列表模式");
  fireEvent.click(screen.getByRole("button", { name: "保存并切换" }));
  expect(await screen.findByText("写入失败")).toBeVisible();
  expect(screen.getByLabelText("规则名称")).toHaveValue("保留修改");
  expect(localStorage.getItem(tabKey)).toBeNull();
  fireEvent.click(
    within(screen.getByLabelText("属性面板")).getByText("告警模板"),
  );
  fireEvent.change(screen.getByLabelText(/消息模板/), {
    target: { value: "" },
  });
  selectTab("列表模式");
  expect(screen.getByRole("button", { name: "保存并切换" })).toBeDisabled();
  expect(screen.getByRole("button", { name: "继续编辑" })).toBeEnabled();
});

it("模拟消息只统计启用的草稿规则，保留不同条件组并展示实际值", async () => {
  const match = {
    all: [{ field: "route_key", op: "eq", value: "ops" }],
    any: [{ field: "metadata.service.name", op: "exists" }],
    none: [{ field: "route_key", op: "prefix", value: "dev" }],
  };
  const test = vi.spyOn(routeAPI, "previewSet").mockResolvedValue({
    current: { rules: [], targets: [] },
    draft: {
      rules: [
        {
          status: "missed",
          conditions: [
            { field: "route_key", op: "eq", matched: false },
            { field: "metadata.service.name", op: "exists", matched: true },
            { field: "route_key", op: "prefix", matched: false },
          ],
        },
        { status: "disabled" },
      ],
      targets: [],
    },
  });
  await openWorkspace([
    { ...rule, match },
    { ...secondRule, match, enabled: false },
  ]);
  fireEvent.click(screen.getByRole("button", { name: "模拟路由" }));
  const editor = within(screen.getByLabelText("模拟消息"));
  fireEvent.click(editor.getByRole("button", { name: "路由键，1 条规则引用" }));
  expect(editor.getByText("生产告警")).toBeVisible();
  expect(editor.queryByText("归档通知")).toBeNull();
  expect(editor.getByText(/全部满足 · 路由键 等于 ops/)).toBeVisible();
  expect(editor.getByText(/均不满足 · 路由键 开头是 dev/)).toBeVisible();
  fireEvent.click(editor.getByText(/补充服务名称/));
  expect(editor.getByText(/规则引用的路径.*service.name/)).toBeVisible();
  fireEvent.click(editor.getByRole("button", { name: "添加元数据" }));
  fireEvent.change(editor.getByLabelText("元数据路径 2"), {
    target: { value: "service.name" },
  });
  fireEvent.change(editor.getByLabelText("元数据值 2"), {
    target: { value: "api" },
  });
  const tags = editor.getByLabelText("标签");
  fireEvent.change(tags, { target: { value: "ops，数据库" } });
  fireEvent.keyDown(tags, { key: "Enter", isComposing: true });
  expect(tags).toHaveValue("数据库");
  fireEvent.keyDown(tags, { key: "Enter" });
  fireEvent.click(editor.getByRole("button", { name: "移除标签 prod" }));
  fireEvent.click(editor.getByRole("button", { name: "开始模拟" }));
  const results = within(await screen.findByLabelText("模拟结果"));
  expect(results.getByText(/草稿命中 0 条规则/)).toBeVisible();
  fireEvent.click(results.getByText(/生产告警 · 未命中/));
  expect(results.getByText("实际值 api · 符合")).toBeVisible();
  expect(test.mock.calls[0][1]).toMatchObject({
    tags: ["ops", "数据库"],
    metadata: { region: "cn", service: { name: "api" } },
  });
  expect(editor.getByLabelText("元数据值 2")).toBeVisible();
  fireEvent.change(editor.getByLabelText("元数据值 2"), {
    target: { value: "worker" },
  });
  expect(results.getByText("消息已修改，请重新模拟")).toBeVisible();
  expect(screen.queryByText("清除结果")).toBeNull();
  fireEvent.click(editor.getByRole("button", { name: "开始模拟" }));
  expect(await results.findByText(/草稿命中 0 条规则/)).toBeVisible();
  expect(test.mock.calls[1][1]).toMatchObject({
    metadata: { service: { name: "worker" } },
  });
  fireEvent.click(screen.getByRole("button", { name: "清除结果" }));
  expect(screen.queryByLabelText("模拟结果")).toBeNull();
  expect(editor.getByLabelText("元数据值 2")).toHaveValue("worker");
  expect(screen.getByRole("button", { name: "撤销" })).toBeDisabled();
});

it("模拟消息可往返切换表单和 JSON，收起后保留无效原文，恢复示例需确认", async () => {
  await openWorkspace([rule]);
  const toggle = screen.getByRole("button", { name: "模拟路由" });
  fireEvent.click(toggle);
  fireEvent.change(screen.getByLabelText("消息级别"), {
    target: { value: "critical" },
  });
  fireEvent.click(screen.getByRole("button", { name: "JSON" }));
  const input = screen.getByLabelText("模拟消息 JSON");
  expect(JSON.parse((input as HTMLTextAreaElement).value).level).toBe(
    "critical",
  );
  fireEvent.change(input, {
    target: { value: '{"source":"ci","metadata":{"count":3}}' },
  });
  fireEvent.click(screen.getByRole("button", { name: "表单" }));
  expect(screen.getByLabelText("消息来源")).toHaveValue("ci");
  fireEvent.click(screen.getByRole("button", { name: "JSON" }));
  fireEvent.change(screen.getByLabelText("模拟消息 JSON"), {
    target: { value: '{"source":' },
  });
  fireEvent.click(toggle);
  fireEvent.click(toggle);
  expect(screen.getByLabelText("模拟消息 JSON")).toHaveValue('{"source":');
  expect(screen.getByRole("button", { name: "表单" })).toBeDisabled();
  expect(screen.getByRole("button", { name: "开始模拟" })).toBeDisabled();
  const reset = screen.getByRole("button", { name: "恢复示例" });
  fireEvent.click(reset);
  fireEvent.click(within(screen.getByRole("alertdialog")).getByText("取消"));
  expect(screen.getByLabelText("模拟消息 JSON")).toHaveValue('{"source":');
  fireEvent.click(reset);
  fireEvent.click(
    within(screen.getByRole("alertdialog")).getByText("恢复示例"),
  );
  await waitFor(() =>
    expect(screen.getByRole("button", { name: "表单" })).toBeEnabled(),
  );
  fireEvent.click(screen.getByRole("button", { name: "表单" }));
  expect(screen.getByLabelText("消息级别")).toHaveValue("warning");
});

it.each(["修改消息", "关闭面板", "编辑规则"])(
  "%s时取消在途模拟，忽略迟到的结果",
  async (action) => {
    let finish!: (result: RouteComparison) => void;
    const test = vi.spyOn(routeAPI, "previewSet").mockImplementation(
      () =>
        new Promise((resolve) => {
          finish = resolve;
        }),
    );
    await openWorkspace([rule]);
    fireEvent.click(screen.getByRole("button", { name: "模拟路由" }));
    fireEvent.click(screen.getByRole("button", { name: "开始模拟" }));
    if (action === "修改消息") {
      fireEvent.change(screen.getByLabelText("消息来源"), {
        target: { value: "ci" },
      });
    } else {
      if (action === "关闭面板")
        fireEvent.click(screen.getByRole("button", { name: "收起模拟路由" }));
      else
        fireEvent.click(
          within(screen.getByLabelText("组件库")).getByTitle(rule.name),
        );
      fireEvent.click(screen.getByRole("button", { name: "模拟路由" }));
    }
    expect(test.mock.calls[0][2].aborted).toBe(true);
    const trace = { rules: [], targets: [] };
    await act(async () => finish({ current: trace, draft: trace }));
    expect(screen.queryByLabelText("模拟结果")).toBeNull();
    expect(screen.getByRole("button", { name: "开始模拟" })).toBeEnabled();
  },
);

it("模拟路由展示去重和跳过原因，修改输入后失效，不发送通知", async () => {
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
  fireEvent.click(screen.getByRole("button", { name: "模拟路由" }));
  fireEvent.click(screen.getByRole("button", { name: "JSON" }));
  const input = screen.getByLabelText("模拟消息 JSON");
  fireEvent.change(input, { target: { value: '{"level":"critical"}' } });
  fireEvent.click(screen.getByRole("button", { name: "开始模拟" }));
  expect(await screen.findByText("投递目标对比")).toBeVisible();
  const results = within(screen.getByLabelText("模拟结果"));
  expect(results.getByText(/第 1 条命中后跳过/)).toBeInTheDocument();
  expect(results.getByText(/与第 1 条重复/)).toBeInTheDocument();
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
  expect(screen.getByLabelText("模拟消息 JSON")).toBe(input);
  fireEvent.focus(input);
  fireEvent.click(screen.getByRole("button", { name: "表单" }));
  expect(screen.getByLabelText("消息级别")).toHaveValue("critical");
  expect(results.getByText("投递目标对比")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "JSON" }));
  expect(screen.getByRole("button", { name: "清除结果" })).toBeVisible();
  fireEvent.change(screen.getByLabelText("模拟消息 JSON"), {
    target: { value: "[]" },
  });
  expect(screen.queryByText("清除结果")).toBeNull();
  expect(screen.queryByText("投递目标对比")).toBeNull();
  expect(results.getByRole("alert")).toHaveTextContent("单条 JSON 消息对象");
  fireEvent.click(results.getByRole("button", { name: "收起结果" }));
  expect(screen.queryByLabelText("模拟结果")).toBeNull();
  expect(screen.getByRole("alert")).toHaveTextContent("单条 JSON 消息对象");
  fireEvent.click(screen.getByRole("button", { name: "开始模拟" }));
  expect(test).toHaveBeenCalledTimes(1);
  expect(apply).not.toHaveBeenCalled();
});

it("模拟完成后收起面板或选择规则会恢复画布，重开只保留上次的模拟消息", async () => {
  vi.spyOn(routeAPI, "previewSet").mockResolvedValue({
    current: { rules: [], targets: [] },
    draft: { rules: [{ status: "missed" }], targets: [] },
  });
  await openWorkspace([rule]);
  const toggle = screen.getByRole("button", { name: "模拟路由" });
  fireEvent.click(toggle);
  fireEvent.change(screen.getByLabelText("消息来源"), {
    target: { value: "ci" },
  });
  fireEvent.click(screen.getByRole("button", { name: "开始模拟" }));
  await screen.findByText("投递目标对比");
  fireEvent.keyDown(toggle, { key: "Escape" });
  expect(screen.queryByText("清除结果")).toBeNull();
  fireEvent.click(toggle);
  expect(screen.queryByLabelText("模拟结果")).toBeNull();
  expect(screen.getByLabelText("消息来源")).toHaveValue("ci");
  fireEvent.click(screen.getByRole("button", { name: "开始模拟" }));
  await screen.findByText("投递目标对比");
  fireEvent.click(
    within(screen.getByLabelText("组件库")).getByTitle(rule.name),
  );
  expect(screen.getByLabelText("规则名称")).toHaveValue(rule.name);
  expect(screen.queryByText("清除结果")).toBeNull();
  expect(screen.getByRole("button", { name: "撤销" })).toBeDisabled();
});

it("Del 只删除画布选择，跳过文本编辑、输入法和长按，取消确认后保留选择", async () => {
  const remove = vi.spyOn(routeAPI, "remove");
  await openWorkspace([rule]);
  const library = within(screen.getByLabelText("组件库"));
  const entry = library.getByTitle(rule.name);
  fireEvent.click(entry);
  const name = screen.getByLabelText("规则名称");
  fireEvent.change(name, { target: { value: "修改后" } });
  fireEvent.keyDown(name, { key: "z", ctrlKey: true });
  expect(name).toHaveValue("修改后");
  fireEvent.keyDown(name, { key: "Delete" });
  fireEvent.keyDown(screen.getByLabelText("搜索通知通道"), { key: "Delete" });
  const filters = library.getByRole("button", { name: "筛选通道" });
  fireEvent.click(filters);
  fireEvent.keyDown(filters, { key: "Delete" });
  fireEvent.keyDown(filters, { key: "Escape" });
  expect(screen.queryByLabelText("通道筛选条件")).toBeNull();
  expect(name).toBeVisible();
  fireEvent.keyDown(entry, { key: "Delete", isComposing: true });
  fireEvent.keyDown(entry, { key: "Delete", repeat: true });
  fireEvent.keyDown(entry, { key: "Backspace" });
  expect(screen.queryByRole("alertdialog")).toBeNull();

  fireEvent.keyDown(entry, { key: "Delete" });
  const dialog = within(await screen.findByRole("alertdialog"));
  expect(dialog.getByText(/修改后.*断开 1 条连线/)).toBeVisible();
  fireEvent.keyDown(dialog.getByRole("button", { name: "取消" }), {
    key: "z",
    ctrlKey: true,
  });
  fireEvent.click(dialog.getByRole("button", { name: "取消" }));
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  expect(screen.getByLabelText("规则名称")).toHaveValue("修改后");
  fireEvent.keyDown(entry, { key: "Escape" });
  expect(screen.queryByLabelText("属性面板")).toBeNull();
  fireEvent.keyDown(entry, { key: "Delete" });
  expect(screen.queryByRole("alertdialog")).toBeNull();
  expect(remove).not.toHaveBeenCalled();
});

it("Ctrl 混选节点后一次确认删除，整批可以一步撤销和重做", async () => {
  const apply = vi.spyOn(routeAPI, "apply");
  const remove = vi.spyOn(routeAPI, "remove");
  await openWorkspace([rule, { ...secondRule, targets: [target] }], true);
  const entry = within(screen.getByLabelText("组件库")).getByTitle(rule.name);
  fireEvent.click(entry);
  const node = screen.getByLabelText("运维群");
  fireEvent.keyDown(node, { key: "Control", ctrlKey: true });
  fireEvent.click(node, { ctrlKey: true });
  fireEvent.keyUp(node, { key: "Control" });
  expect(screen.getByText("已选中 2 个节点")).toBeVisible();
  expect(screen.queryByLabelText("属性面板")).toBeNull();
  fireEvent.keyDown(node, { key: "Delete" });
  const dialog = within(await screen.findByRole("alertdialog"));
  expect(
    dialog.getByText(/1 条规则、1 个通道节点，同时断开 2 条连线/),
  ).toBeVisible();
  fireEvent.click(dialog.getByRole("button", { name: "删除" }));
  await waitFor(() => expect(screen.queryByLabelText("运维群")).toBeNull());
  expect(entry).not.toBeInTheDocument();
  const canvas = screen.getByRole("tabpanel");
  fireEvent.keyDown(canvas, { key: "z", ctrlKey: true });
  expect(screen.getByRole("button", { name: "撤销" })).toBeDisabled();
  expect(await screen.findByLabelText("运维群")).toBeInTheDocument();
  fireEvent.keyDown(canvas, { key: "y", ctrlKey: true });
  await waitFor(() => expect(screen.queryByLabelText("运维群")).toBeNull());
  expect(apply).not.toHaveBeenCalled();
  expect(remove).not.toHaveBeenCalled();
});

it("从属性面板选中的连线可直接删除，快捷键撤销和重做只影响这一条投递", async () => {
  const apply = vi
    .spyOn(routeAPI, "apply")
    .mockImplementation(async (data) => ({
      ...data,
      version: "v2",
    }));
  await openWorkspace([
    { ...rule, targets: [target, { ...target, template_id: "summary" }] },
  ]);
  const entry = screen.getByRole("button", { name: "定位通道 运维群" });
  fireEvent.click(entry);
  fireEvent.click(
    within(screen.getByLabelText("属性面板")).getByText("汇总模板"),
  );
  fireEvent.keyDown(screen.getByLabelText("投递方式"), { key: "Delete" });
  expect(screen.getByText("投递设置")).toBeVisible();
  fireEvent.keyDown(screen.getByLabelText("属性面板"), { key: "Delete" });
  expect(screen.queryByRole("alertdialog")).toBeNull();
  expect(screen.queryByLabelText("属性面板")).toBeNull();
  expect(apply).not.toHaveBeenCalled();
  fireEvent.keyDown(entry, { key: "z", metaKey: true });
  expect(screen.getByRole("button", { name: "保存并生效" })).toBeDisabled();
  fireEvent.keyDown(entry, { key: "Z", metaKey: true, shiftKey: true });
  fireEvent.click(screen.getByRole("button", { name: "保存并生效" }));
  expect(apply.mock.calls[0][0].items).toEqual([rule]);
  await screen.findByRole("button", { name: "添加规则" });
});

it("显式提交删除项，版本冲突保留草稿，放弃前需要确认", async () => {
  const apply = vi
    .spyOn(routeAPI, "apply")
    .mockRejectedValue(new APIError("过期", "", "ROUTE_VERSION_CONFLICT", 409));
  await openWorkspace();
  fireEvent.click(
    within(screen.getByLabelText("组件库")).getByTitle(rule.name),
  );
  fireEvent.click(screen.getByRole("button", { name: "删除规则" }));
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
  expect(screen.queryByTitle(rule.name)).toBeNull();
  selectTab("列表模式");
  expect(screen.getByRole("button", { name: "保存并切换" })).toBeDisabled();
  fireEvent.click(screen.getByRole("button", { name: "继续编辑" }));
  fireEvent.click(screen.getByRole("button", { name: "重新加载" }));
  fireEvent.click(await screen.findByRole("button", { name: "继续编辑" }));
  expect(screen.getByRole("button", { name: "保存并生效" })).toBeDisabled();
  expect(screen.queryByTitle(rule.name)).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "重新加载" }));
  fireEvent.click(await screen.findByRole("button", { name: "放弃修改" }));
  expect(
    await screen.findByRole("button", { name: "01 生产告警" }),
  ).toBeVisible();
  expect(screen.queryByText("未保存")).toBeNull();
});

it("画布直接添加停用规则和独立通道，撤销重做后提交布局且不发送临时 ID", async () => {
  const apply = vi
    .spyOn(routeAPI, "apply")
    .mockImplementation(async (data) => ({
      ...data,
      version: "v2",
      items: data.items.map((r) => (r.id ? r : { ...r, id: "created" })),
    }));
  await openWorkspace([rule]);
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
  await openWorkspace(
    [
      { ...rule, targets: [target, summary] },
      { ...secondRule, targets: [target] },
    ],
    true,
  );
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
  await openWorkspace([rule, { ...secondRule, targets: [target] }], true);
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
  await openWorkspace(items, true);
  const locate = await screen.findByRole("button", { name: "定位通道 运维群" });
  fireEvent.click(locate);
  fireEvent.click(screen.getByRole("button", { name: "按规则拆分" }));
  expect(locate).toHaveTextContent("2");
  fireEvent.click(screen.getByRole("button", { name: "撤销" }));
  expect(locate).toHaveTextContent("1");
  fireEvent.click(screen.getByRole("button", { name: "重做" }));
  fireEvent.click(locate);
  const selected = screen.getByLabelText("定位节点") as HTMLSelectElement;
  const secondNode = selected.value;
  fireEvent.change(selected, { target: { value: "channel:shared" } });
  expect(screen.queryByText("汇总模板")).toBeNull();
  fireEvent.change(screen.getByLabelText("定位节点"), {
    target: { value: secondNode },
  });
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

it("千条通道按需渲染，名称、短 ID 和平台可搜索，组合筛选跟随节点增删", async () => {
  const extras = Array.from({ length: 998 }, (_, i) => ({
    ...channel,
    id: "id-" + i,
    name: "邮件通知 " + i,
    short_id: "mail-" + i,
    provider_type: "smtp",
    enabled: i !== 997,
  }));
  mountRoutes([rule], false, [...channels, ...extras]);
  const library = within(await screen.findByLabelText("组件库"));
  const list = within(library.getByLabelText("通知通道列表"));
  expect(list.getAllByRole("listitem").length).toBeLessThan(20);
  const search = library.getByLabelText("搜索通知通道");
  const query = (value: string) =>
    fireEvent.change(search, { target: { value } });
  query("旧通道");
  expect(await library.findByText("无匹配通道")).toBeVisible();
  query("MAIL-997");
  expect(
    await list.findByRole("button", { name: "添加通道 邮件通知 997" }),
  ).toBeVisible();
  query("仅测试");
  expect(await library.findByText("2/1000 个通道")).toBeVisible();
  fireEvent.click(library.getByRole("button", { name: "筛选通道" }));
  fireEvent.change(library.getByLabelText("平台类型"), {
    target: { value: "fake" },
  });
  fireEvent.change(library.getByLabelText("通道状态"), {
    target: { value: "enabled" },
  });
  fireEvent.change(library.getByLabelText("画布使用情况"), {
    target: { value: "unused" },
  });
  fireEvent.click(library.getByRole("button", { name: /完成/ }));
  expect(library.getByText("1/1000 个通道")).toBeVisible();
  fireEvent.click(list.getByRole("button", { name: "添加通道 值班群" }));
  expect(library.getByText("无匹配通道")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "撤销" }));
  expect(list.getByRole("button", { name: "添加通道 值班群" })).toBeVisible();
  fireEvent.click(library.getByRole("button", { name: "单独展开匹配顺序" }));
  expect(search).not.toBeVisible();
  fireEvent.click(library.getByRole("button", { name: "恢复分区" }));
  expect(search).toHaveValue("仅测试");
  fireEvent.click(library.getByRole("button", { name: "重置" }));
  expect(
    await list.findByRole("button", { name: "添加通道 运维群" }),
  ).toBeVisible();
});

it("搜索规则保持相邻项与真实位次，支持中文输入法、循环定位和指定序号", async () => {
  const items = Array.from({ length: 200 }, (_, i) => ({
    ...rule,
    id: "r" + i,
    priority: (i + 1) * 10,
    name: (i === 0 || i === 199 ? "巡检 " : "任务 ") + (i + 1),
    targets: [],
  }));
  await openWorkspace(items);
  const list = within(screen.getByLabelText("匹配顺序列表"));
  const search = screen.getByLabelText("搜索规则");
  fireEvent.change(search, { target: { value: "巡检" } });
  expect(await screen.findByText("1/2 个匹配")).toBeVisible();
  expect(list.getByTitle("任务 2")).toBeVisible();
  expect(list.getAllByRole("listitem").length).toBeLessThan(20);
  fireEvent.keyDown(search, { key: "Enter", isComposing: true });
  expect(screen.queryByLabelText("规则名称")).toBeNull();
  fireEvent.keyDown(search, { key: "Enter" });
  expect(screen.getByLabelText("规则名称")).toHaveValue("巡检 1");
  fireEvent.keyDown(search, { key: "Enter", shiftKey: true });
  expect(screen.getByLabelText("规则名称")).toHaveValue("巡检 200");
  expect(list.getByTitle("任务 199")).toBeVisible();
  fireEvent.change(search, { target: { value: "#128" } });
  fireEvent.keyDown(search, { key: "Enter" });
  expect(screen.getByLabelText("规则名称")).toHaveValue("任务 128");
  expect(list.getByTitle("任务 128")).toHaveAttribute("aria-current", "true");
  fireEvent.change(search, { target: { value: "#201" } });
  expect(await screen.findByText("无匹配规则")).toBeVisible();
  expect(list.getByTitle("任务 128")).toBeVisible();
  expect(screen.getByRole("button", { name: "撤销" })).toBeDisabled();
});

it("指定目标序号校验边界，跨行移动只记一步并保留节点坐标和绑定", async () => {
  const apply = vi
    .spyOn(routeAPI, "apply")
    .mockImplementation(async (data) => ({ ...data, version: "v2" }));
  const third = { ...rule, id: "third", name: "紧急提醒", priority: 30 };
  await openWorkspace([rule, secondRule, third], true);
  fireEvent.keyDown(screen.getByRole("button", { name: "更多操作 生产告警" }), {
    key: "Enter",
  });
  fireEvent.click(
    await screen.findByRole("menuitem", { name: "移到指定序号" }),
  );
  const dialog = within(await screen.findByRole("dialog"));
  const input = dialog.getByLabelText("目标序号");
  const move = dialog.getByRole("button", { name: "移动" });
  for (const value of ["0", "1", "1.5", "4", ""]) {
    fireEvent.change(input, { target: { value } });
    expect(move).toBeDisabled();
  }
  fireEvent.change(input, { target: { value: "3" } });
  fireEvent.click(move);
  expect(
    await screen.findByRole("button", { name: "03 生产告警" }),
  ).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "撤销" }));
  expect(screen.getByRole("button", { name: "01 生产告警" })).toBeVisible();
  expect(screen.getByRole("button", { name: "撤销" })).toBeDisabled();
  fireEvent.click(screen.getByRole("button", { name: "重做" }));
  fireEvent.click(screen.getByRole("button", { name: "保存并生效" }));
  const draft = apply.mock.calls[0][0];
  expect(draft.items.map((r) => r.id)).toEqual(["two", "third", "ops"]);
  expect(draft.layout?.rules).toEqual([
    { x: 5, y: 100 },
    { x: 10, y: 200 },
    { x: 0, y: 0 },
  ]);
  expect(draft.layout?.target_nodes).toEqual([["n2"], ["shared"], ["shared"]]);
  await screen.findByRole("button", { name: "添加规则" });
});
