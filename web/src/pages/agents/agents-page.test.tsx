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

it("手动刷新同时重读通道，忽略旧节点结果，关联数据不可用时隐藏删除入口", async () => {
  const fleet = (name: string) => ({
    groups: [{ id: "g", name, proxy: "" }],
    nodes: [],
  });
  let finish!: (data: ReturnType<typeof fleet>) => void;
  vi.spyOn(agentAPI, "list")
    .mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finish = resolve;
        }),
    )
    .mockResolvedValue(fleet("新分组"));
  const channels = vi
    .spyOn(channelAPI, "list")
    .mockResolvedValueOnce([])
    .mockRejectedValueOnce(new Error("关联加载失败"))
    .mockResolvedValue([]);
  render(
    <ConfirmProvider>
      <AgentsPage />
    </ConfirmProvider>,
  );
  const refresh = screen.getByRole("button", { name: "刷新" });
  fireEvent.click(refresh);
  await screen.findByText("关联加载失败");
  await act(async () => finish(fleet("旧分组")));
  expect(screen.getByText("新分组")).toBeVisible();
  expect(screen.queryByText("删除分组")).toBeNull();
  fireEvent.click(refresh);
  expect(await screen.findByText("删除分组")).toBeVisible();
  expect(screen.queryByText("关联加载失败")).toBeNull();
  expect(channels).toHaveBeenCalledTimes(3);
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

function performanceFor(channel_id: string, provider = 65): AgentPerformance {
  return {
    channel_id,
    group_id: "default",
    strategy: "capacity",
    reason: "capacity",
    selected: "a",
    nodes: [
      {
        id: "a",
        name: "香港",
        provider_ms: provider,
        rtt_ms: 30,
        estimated_ms: provider + 30,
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
    name: "各节点的通道性能",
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

it("按节点合并多个通道，表头只出现一次，首选及调度原因与各通道的指标匹配", async () => {
  const first = performanceFor("0");
  const second = performanceFor("1", 120);
  const tokyo = {
    ...first.nodes[0],
    id: "b",
    name: "东京",
    provider_ms: 43,
    estimated_ms: 73,
  };
  vi.spyOn(agentAPI, "performance")
    .mockResolvedValueOnce({
      ...first,
      nodes: [...first.nodes, tokyo],
      selected: "b",
      reason: "latency",
    })
    .mockResolvedValueOnce({
      ...second,
      reason: "cold",
      nodes: [
        { ...tokyo, provider_ms: null, estimated_ms: null, samples: 0 },
        ...second.nodes,
      ],
    });
  await renderChannels(["邮件通知", "告警通道"]);
  const dialog = screen.getByRole("dialog");
  expect(dialog).toHaveAccessibleDescription(
    "默认组 · 2 个通道 · 2 个投递节点 · 延迟优先",
  );
  const table = within(dialog).getByRole("table");
  expect(within(table).getAllByRole("columnheader")).toHaveLength(5);
  expect(
    within(table)
      .getAllByRole("heading")
      .map((el) => el.textContent),
  ).toEqual(["东京", "香港"]);
  const tokyoRows = within(
    within(table).getByRole("rowgroup", { name: "东京" }),
  );
  const hkRows = within(within(table).getByRole("rowgroup", { name: "香港" }));
  const mail = tokyoRows.getByRole("row", { name: /邮件通知/ });
  expect(mail).toHaveTextContent("当前首选");
  expect(mail).toHaveTextContent("预计投递耗时最短");
  expect(mail).toHaveTextContent("73 ms");
  const alert = tokyoRows.getByRole("row", { name: /告警通道/ });
  expect(alert).not.toHaveTextContent("当前首选");
  expect(within(alert).getAllByText("—")).toHaveLength(2);
  expect(hkRows.getByRole("row", { name: /邮件通知/ })).toHaveTextContent(
    "95 ms",
  );
  const preferred = hkRows.getByRole("row", { name: /告警通道/ });
  expect(preferred).toHaveTextContent("当前首选");
  expect(preferred).toHaveTextContent("样本不足");
  expect(preferred).toHaveTextContent("150 ms");
  expect(within(table).getAllByText("当前首选")).toHaveLength(2);
  expect(within(dialog).getAllByText(/预计耗时为/)).toHaveLength(1);
});

it("同名节点按 ID 分区，未选出首选时保留各节点指标并只提示一次原因", async () => {
  const data = performanceFor("0");
  vi.spyOn(agentAPI, "performance").mockResolvedValue({
    ...data,
    reason: "busy",
    selected: undefined,
    nodes: [...data.nodes, { ...data.nodes[0], id: "b" }],
  });
  await renderChannels(["邮件通知"]);
  const dialog = within(screen.getByRole("dialog"));
  expect(dialog.getAllByRole("heading", { name: "香港" })).toHaveLength(2);
  expect(dialog.getAllByText("95 ms")).toHaveLength(2);
  expect(dialog.getByText("主用节点已满，等待空位")).toBeVisible();
  expect(dialog.queryByText("当前首选")).toBeNull();
});

it("单节点保留通道顺序，单独重试失败项，统一刷新保留旧数据和滚动位置", async () => {
  const performance = vi
    .spyOn(agentAPI, "performance")
    .mockRejectedValueOnce(new Error("查询超时"))
    .mockResolvedValueOnce(performanceFor("1", 90))
    .mockResolvedValueOnce(performanceFor("0"));
  await renderChannels(["邮件通知", "告警通道"]);
  const dialog = screen.getByRole("dialog");
  expect(dialog).toHaveAccessibleDescription(
    "默认组 · 2 个通道 · 1 个投递节点 · 延迟优先",
  );
  const table = within(dialog).getByRole("table");
  expect(within(dialog).getByRole("alert")).toHaveTextContent(
    /邮件通知.*查询超时/,
  );
  expect(within(table).getByText("120 ms")).toBeVisible();
  fireEvent.click(
    within(dialog).getByRole("button", { name: /重试.*邮件通知/ }),
  );
  expect(await within(table).findByText("95 ms")).toBeVisible();
  expect(performance.mock.calls.map(([id]) => id)).toEqual(["0", "1", "0"]);
  expect(within(table).getByRole("heading", { name: "香港" })).toBeVisible();
  const rows = within(table).getAllByRole("rowheader", {
    name: /邮件通知|告警通道/,
  });
  expect(rows[0]).toHaveTextContent("邮件通知");
  expect(rows[1]).toHaveTextContent("告警通道");

  let finish!: (data: AgentPerformance) => void;
  performance
    .mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finish = resolve;
        }),
    )
    .mockRejectedValueOnce(new Error("刷新失败"));
  const scrollArea = () => within(dialog).getByRole("table").parentElement!;
  scrollArea().scrollTop = 120;
  const refresh = within(dialog).getByRole("button", { name: "刷新数据" });
  fireEvent.click(refresh);
  expect(refresh).toBeDisabled();
  expect(within(table).getByText("95 ms")).toBeVisible();
  expect(await within(dialog).findByRole("alert")).toHaveTextContent(
    /告警通道.*刷新失败/,
  );
  expect(within(table).getByText("120 ms")).toBeVisible();
  await act(async () => finish(performanceFor("0", 50)));
  expect(within(table).getByText("80 ms")).toBeVisible();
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
    within(screen.getByRole("dialog")).getByRole("table"),
  ).toHaveTextContent("短信");
  expect(screen.getAllByRole("status")).toHaveLength(4);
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
  await act(async () => finish.get("0")!(performanceFor("0", 999)));
  expect(performance).toHaveBeenCalledTimes(4);
  await act(async () => {
    fireEvent.click(trigger);
  });
  expect(screen.queryByText("999 ms")).toBeNull();
  expect(screen.queryByRole("table")).toBeNull();
  expect(performance).toHaveBeenCalledTimes(7);
});
