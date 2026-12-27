import { afterEach, expect, it, vi } from "vitest";
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { agentAPI } from "@/api/agents";
import { channelAPI } from "@/api/channels";
import { ConfirmProvider } from "@/contexts/confirm";
import { AgentsPage } from "./agents-page";

afterEach(() => vi.restoreAllMocks());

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
  expect(screen.queryByText("删除组")).toBeNull();
  expect(screen.getByText("75.0%")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "管理" }));
  return { dialog: within(screen.getByRole("dialog")), change, node };
}

it("preserves node settings without sending runtime counters when entering maintenance", async () => {
  const { dialog, change, node } = await editNode();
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

it("loads performance only on request and edits group strategy", async () => {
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
    .mockResolvedValue({
      channel_id: "tg",
      group_id: "default",
      strategy: "capacity",
      reason: "capacity",
      selected: "a",
      nodes: [
        {
          id: "a",
          name: "香港",
          provider_ms: 65,
          rtt_ms: 30,
          estimated_ms: 95,
          samples: 10,
        },
      ],
    });
  const change = vi
    .spyOn(agentAPI, "change")
    .mockResolvedValue({ id: "default" });
  render(
    <ConfirmProvider>
      <AgentsPage />
    </ConfirmProvider>,
  );
  fireEvent.click(await screen.findByText("1 个关联通道"));
  expect(performance).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText("节点性能"));
  expect(await screen.findByText("95 ms")).toBeTruthy();
  expect(screen.getByText("当前首选")).toBeTruthy();
  fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
  fireEvent.click(screen.getByText("编辑组"));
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
