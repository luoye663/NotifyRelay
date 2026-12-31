import { afterEach, expect, it, vi } from "vitest";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { agentAPI, type AgentPerformance } from "@/api/agents";
import { channelAPI } from "@/api/channels";
import { ConfirmProvider } from "@/contexts/confirm";
import { AgentsPage } from "./agents-page";

afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
});

async function editNode() {
  const node = {
    id: "hk",
    group_id: "default",
    name: "香港节点",
    priority: 10,
    capacity: 20,
    delivery: true,
    push: true,
    address: "hk.example.org:26549",
    wss_url: "",
    proxy: "direct",
    draining: false,
    agent_wss_inner_tls: true,
    push_wss_inner_tls: null,
  };
  vi.spyOn(channelAPI, "list").mockResolvedValue([]);
  vi.spyOn(agentAPI, "list").mockResolvedValue({
    groups: [{ id: "default", name: "默认组", proxy: "", backlog: 2 }],
    nodes: [
      {
        ...node,
        registered: true,
        online: true,
        version: "dev",
        inflight: 3,
        rtt_ms: 9,
        attempts: 4,
        success: 3,
        devices: 5,
      },
    ],
  });
  const change = vi
    .spyOn(agentAPI, "change")
    .mockResolvedValue({ id: node.id });
  render(
    <ConfirmProvider>
      <AgentsPage />
    </ConfirmProvider>,
  );
  await screen.findByText(node.name);
  expect(screen.queryByText("删除分组")).toBeNull();
  expect(screen.getByText("75.0%")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "管理" }));
  return { dialog: within(screen.getByRole("dialog")), change, node };
}

it("preserves node settings without sending runtime counters when entering maintenance", async () => {
  const { dialog, change, node } = await editNode();
  expect(dialog.getByRole("checkbox", { name: "通道投递" })).toBeChecked();
  fireEvent.click(dialog.getByText("维护模式"));
  fireEvent.click(dialog.getByRole("button", { name: "保存" }));
  await waitFor(() =>
    expect(change).toHaveBeenCalledWith("node", node.id, {
      ...node,
      draining: true,
    }),
  );
});

it("requires confirmation before switching the agent to outer WSS only", async () => {
  const { dialog, change, node } = await editNode();
  fireEvent.change(dialog.getByRole("combobox", { name: /主节点与 Agent/ }), {
    target: { value: "false" },
  });
  fireEvent.click(dialog.getByRole("button", { name: "保存" }));
  const confirm = await screen.findByRole("button", { name: "确认关闭" });
  expect(change).not.toHaveBeenCalled();
  fireEvent.click(confirm);
  await waitFor(() =>
    expect(change).toHaveBeenCalledWith(
      "node",
      node.id,
      {
        ...node,
        agent_wss_inner_tls: false,
      },
      true,
    ),
  );
});

it("enables a single embedded node without agent enrollment", async () => {
  vi.spyOn(channelAPI, "list").mockResolvedValue([]);
  vi.spyOn(agentAPI, "list").mockResolvedValue({
    groups: [{ id: "default", name: "默认组", proxy: "" }],
    nodes: [],
  });
  const change = vi
    .spyOn(agentAPI, "change")
    .mockResolvedValue({ id: "embedded" });
  render(
    <ConfirmProvider>
      <AgentsPage />
    </ConfirmProvider>,
  );
  await screen.findByText("默认组");
  fireEvent.click(screen.getByRole("button", { name: "内嵌节点" }));
  const dialog = within(screen.getByRole("dialog"));
  expect(dialog.queryByText(/主节点与 Agent/)).toBeNull();
  expect(dialog.getByRole("checkbox", { name: "通道投递" })).toBeChecked();
  expect(
    dialog
      .getByRole("checkbox", { name: "启用内嵌节点" })
      .getAttribute("aria-checked"),
  ).toBe("false");
  fireEvent.click(dialog.getByText("启用内嵌节点"));
  fireEvent.click(dialog.getByRole("button", { name: "保存" }));
  await waitFor(() =>
    expect(change).toHaveBeenCalledWith(
      "embedded",
      "",
      expect.objectContaining({
        enabled: true,
        delivery: true,
        group_id: "default",
      }),
    ),
  );
});

it("新建分组紧邻添加节点，节点默认启用通道投递且必须保留至少一种能力", async () => {
  vi.spyOn(channelAPI, "list").mockResolvedValue([]);
  vi.spyOn(agentAPI, "list").mockResolvedValue({
    groups: [{ id: "default", name: "默认组", proxy: "" }],
    nodes: [],
  });
  render(
    <ConfirmProvider>
      <AgentsPage />
    </ConfirmProvider>,
  );
  await screen.findByText("默认组");
  const header = within(screen.getByRole("banner"));
  expect(
    header.getAllByRole("button").map((button) => button.textContent),
  ).toEqual(["刷新", "内嵌节点", "新建分组", "添加节点"]);
  fireEvent.click(header.getByRole("button", { name: "新建分组" }));
  const group = within(screen.getByRole("dialog", { name: "新建分组" }));
  fireEvent.click(group.getByRole("button", { name: "取消" }));
  fireEvent.click(header.getByRole("button", { name: "添加节点" }));
  const node = within(screen.getByRole("dialog", { name: "新建节点" }));
  const delivery = node.getByRole("checkbox", { name: "通道投递" });
  expect(delivery).toBeChecked();
  fireEvent.click(delivery);
  expect(node.getByRole("button", { name: "保存" })).toBeDisabled();
  fireEvent.click(node.getByRole("checkbox", { name: "原生推送" }));
  expect(node.getByRole("button", { name: "保存" })).toBeEnabled();
});

function performanceFor(channel_id: string, name = "香港"): AgentPerformance {
  return {
    channel_id,
    group_id: "default",
    strategy: "capacity",
    reason: "capacity",
    selected: "a",
    nodes: [
      {
        id: "a",
        name,
        provider_ms: 65,
        rtt_ms: 30,
        estimated_ms: 95,
        samples: 10,
      },
    ],
  };
}

it("通道弹窗只显示当前组未归档的通道，节点刷新后保留弹窗，原生推送仅展示名称", async () => {
  vi.useFakeTimers();
  const performance = vi.spyOn(agentAPI, "performance").mockResolvedValue({
    ...performanceFor("mail"),
    reason: "offline",
    selected: undefined,
    nodes: [],
  });
  vi.spyOn(channelAPI, "list").mockResolvedValue([
    {
      id: "mail",
      name: "邮件通知",
      provider_type: "smtp",
      agent_groups: ["default"],
    },
    {
      id: "push",
      name: "手机推送",
      provider_type: "notifyrelay",
      agent_groups: ["default", "other"],
    },
    {
      id: "old",
      name: "旧通道",
      provider_type: "smtp",
      agent_groups: ["empty"],
      archived_at: "2026-01-01",
    },
  ] as Awaited<ReturnType<typeof channelAPI.list>>);
  const groups = [
    { id: "default", name: "默认组", proxy: "", backlog: 0 },
    { id: "other", name: "备用组", proxy: "" },
    { id: "empty", name: "空分组", proxy: "" },
  ];
  const list = vi
    .spyOn(agentAPI, "list")
    .mockResolvedValue({ groups, nodes: [] });
  await act(async () => {
    render(
      <ConfirmProvider>
        <AgentsPage />
      </ConfirmProvider>,
    );
  });
  const first = screen.getByRole("button", {
    name: "查看「默认组」关联的 2 个通道",
  });
  const second = screen.getByRole("button", {
    name: "查看「备用组」关联的 1 个通道",
  });
  expect(screen.getAllByRole("button", { name: /关联的/ })).toHaveLength(2);
  expect(screen.queryByText(/条积压/)).toBeNull();
  expect(screen.queryByText("邮件通知")).toBeNull();
  expect(performance).not.toHaveBeenCalled();
  await act(async () => {
    fireEvent.click(first);
  });
  const dialog = screen.getByRole("dialog", { name: "关联通道" });
  expect(dialog).toHaveAccessibleDescription("默认组 · 2 个通道 · 容量优先");
  expect(within(dialog).getByText("邮件通知")).toBeVisible();
  expect(within(dialog).getByText("原生推送")).toBeVisible();
  expect(within(dialog).getByText("没有可用节点")).toBeVisible();
  expect(within(dialog).queryByRole("table")).toBeNull();
  expect(performance).toHaveBeenCalledWith("mail", expect.any(AbortSignal));
  list.mockResolvedValue({
    groups: [{ ...groups[0], backlog: 3 }, ...groups.slice(1)],
    nodes: [],
  });
  await act(async () => {
    await vi.advanceTimersByTimeAsync(10000);
  });
  expect(screen.getByText("3 条积压")).toBeInTheDocument();
  expect(dialog).toBeVisible();
  expect(performance).toHaveBeenCalledTimes(1);
  fireEvent.keyDown(dialog, { key: "Escape" });
  await act(async () => {
    await vi.advanceTimersByTimeAsync(0);
  });
  expect(first).toHaveFocus();
  await act(async () => {
    fireEvent.click(second);
  });
  expect(screen.getByRole("dialog")).toHaveAccessibleDescription(
    "备用组 · 1 个通道 · 容量优先",
  );
  expect(screen.queryByText("邮件通知")).toBeNull();
  expect(screen.getByText("手机推送")).toBeVisible();
  expect(screen.queryByText(/预计耗时为/)).toBeNull();
  expect(screen.queryByRole("button", { name: "刷新数据" })).toBeNull();
  expect(performance).toHaveBeenCalledTimes(1);
});

it("打开弹窗即显示当前首选和节点指标，关闭后可编辑分组策略", async () => {
  vi.spyOn(channelAPI, "list").mockResolvedValue([
    {
      id: "tg",
      name: "告警通道",
      provider_type: "telegram",
      agent_groups: ["default"],
    },
  ] as Awaited<ReturnType<typeof channelAPI.list>>);
  vi.spyOn(agentAPI, "list").mockResolvedValue({
    groups: [
      { id: "default", name: "默认组", proxy: "", strategy: "capacity" },
    ],
    nodes: [],
  });
  const performance = vi
    .spyOn(agentAPI, "performance")
    .mockResolvedValue(performanceFor("tg"));
  const change = vi
    .spyOn(agentAPI, "change")
    .mockResolvedValue({ id: "default" });
  render(
    <ConfirmProvider>
      <AgentsPage />
    </ConfirmProvider>,
  );
  const trigger = await screen.findByRole("button", {
    name: /关联的 1 个通道/,
  });
  expect(performance).not.toHaveBeenCalled();
  fireEvent.click(trigger);
  const dialog = screen.getByRole("dialog", { name: "关联通道" });
  const table = await within(dialog).findByRole("table", {
    name: "「告警通道」的节点性能",
  });
  expect(within(dialog).getByText("按剩余容量分配")).toBeVisible();
  expect(within(table).getByText("当前首选")).toBeVisible();
  for (const value of ["65 ms", "30 ms", "95 ms", "10"]) {
    expect(within(table).getByText(value)).toBeVisible();
  }
  fireEvent.keyDown(dialog, { key: "Escape" });
  await waitFor(() => expect(trigger).toHaveFocus());
  fireEvent.click(screen.getByText("编辑分组"));
  fireEvent.change(screen.getByRole("combobox", { name: /调度策略/ }), {
    target: { value: "latency" },
  });
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() =>
    expect(change).toHaveBeenCalledWith(
      "group",
      "default",
      expect.objectContaining({ strategy: "latency" }),
    ),
  );
});

async function renderChannels(names: string[]) {
  vi.spyOn(agentAPI, "list").mockResolvedValue({
    groups: [{ id: "default", name: "默认组", proxy: "", strategy: "latency" }],
    nodes: [],
  });
  vi.spyOn(channelAPI, "list").mockResolvedValue(
    names.map((name, index) => ({
      id: String(index),
      name,
      provider_type: "smtp",
      agent_groups: ["default"],
    })) as Awaited<ReturnType<typeof channelAPI.list>>,
  );
  render(
    <ConfirmProvider>
      <AgentsPage />
    </ConfirmProvider>,
  );
  const trigger = await screen.findByRole("button", { name: /关联的/ });
  await act(async () => {
    fireEvent.click(trigger);
  });
  return trigger;
}

it("按原顺序展示各通道，单独重试失败项，统一刷新保留旧数据和滚动位置", async () => {
  const performance = vi
    .spyOn(agentAPI, "performance")
    .mockRejectedValueOnce(new Error("查询超时"))
    .mockResolvedValueOnce(performanceFor("1", "上海"))
    .mockResolvedValueOnce(performanceFor("0", "北京"));
  await renderChannels(["邮件通知", "告警通道"]);
  const dialog = screen.getByRole("dialog");
  expect(dialog).toHaveAccessibleDescription("默认组 · 2 个通道 · 延迟优先");
  const [mail, alerts] = within(dialog).getAllByRole("listitem");
  expect(within(mail).getByRole("alert")).toHaveTextContent("查询超时");
  expect(within(alerts).getByText("上海")).toBeVisible();
  fireEvent.click(within(mail).getByRole("button", { name: /重试/ }));
  expect(await within(mail).findByText("北京")).toBeVisible();
  expect(performance.mock.calls.map(([id]) => id)).toEqual(["0", "1", "0"]);
  expect(
    within(dialog)
      .getAllByRole("table")
      .map((table) => table.getAttribute("aria-label")),
  ).toEqual(["「邮件通知」的节点性能", "「告警通道」的节点性能"]);
  expect(within(dialog).getAllByText(/预计耗时为/)).toHaveLength(1);

  let finish!: (data: AgentPerformance) => void;
  performance
    .mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finish = resolve;
        }),
    )
    .mockRejectedValueOnce(new Error("刷新失败"));
  const scrollArea = () => within(dialog).getByRole("list").parentElement!;
  scrollArea().scrollTop = 120;
  const refresh = within(dialog).getByRole("button", { name: "刷新数据" });
  fireEvent.click(refresh);
  expect(refresh).toBeDisabled();
  expect(within(mail).getByText("北京")).toBeVisible();
  expect(await within(alerts).findByRole("alert")).toHaveTextContent(
    "刷新失败",
  );
  expect(within(alerts).getByText("上海")).toBeVisible();
  await act(async () => finish(performanceFor("0", "广州")));
  expect(within(mail).getByText("广州")).toBeVisible();
  expect(scrollArea().scrollTop).toBe(120);
  expect(refresh).toBeEnabled();
  expect(performance.mock.calls.map(([id]) => id)).toEqual([
    "0",
    "1",
    "0",
    "0",
    "1",
  ]);
});

it("性能请求最多三个并发，逐个显示结果，关闭取消在途请求并丢弃队列", async () => {
  const finish = new Map<string, (data: AgentPerformance) => void>();
  const performance = vi
    .spyOn(agentAPI, "performance")
    .mockImplementation(
      (id) => new Promise((resolve) => finish.set(id, resolve)),
    );
  const trigger = await renderChannels([
    "邮件通知",
    "告警通道",
    "短信",
    "通知",
    "日志",
  ]);
  expect(performance.mock.calls.map(([id]) => id)).toEqual(["0", "1", "2"]);
  expect(screen.getAllByRole("status")).toHaveLength(5);
  await act(async () => finish.get("2")!(performanceFor("2")));
  expect(
    screen.getByRole("table", { name: "「短信」的节点性能" }),
  ).toBeVisible();
  expect(performance.mock.calls.map(([id]) => id)).toEqual([
    "0",
    "1",
    "2",
    "3",
  ]);
  fireEvent.click(screen.getByRole("button", { name: "关闭" }));
  for (const [, signal] of performance.mock.calls) {
    expect(signal?.aborted).toBe(true);
  }
  await waitFor(() => expect(trigger).toHaveFocus());
  await act(async () => finish.get("0")!(performanceFor("0", "过期响应")));
  expect(performance).toHaveBeenCalledTimes(4);
  await act(async () => {
    fireEvent.click(trigger);
  });
  expect(screen.queryByText("过期响应")).toBeNull();
  expect(screen.queryByRole("table")).toBeNull();
  expect(performance).toHaveBeenCalledTimes(7);
});
