import { act, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { channelAPI, type Channel } from "@/api/channels";
import { deliveryAPI, type Delivery } from "@/api/tokens-deliveries-digests";
import { ChannelHealthDialog } from "./channel-health-dialog";

beforeEach(() => {
  vi.useFakeTimers();
  vi.spyOn(channelAPI, "health").mockResolvedValue({ status: "unknown" });
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

function dialog(
  testId: string,
  provider = "webhook",
  reload = vi.fn(async () => {}),
) {
  const channel = {
    id: "ch",
    name: "告警",
    provider_type: provider,
  } as Channel;
  return (
    <MemoryRouter>
      <ChannelHealthDialog
        id="ch"
        channel={channel}
        testId={testId}
        reload={reload}
        onClose={vi.fn()}
      />
    </MemoryRouter>
  );
}

async function advance(ms = 2000) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

function steps() {
  return within(screen.getByRole("list", { name: "投递进度" })).getAllByRole(
    "listitem",
  );
}

it("原生通道入箱时刷新健康和列表，后续接收和已读只更新进度", async () => {
  const reload = vi.fn(async () => {});
  const get = vi
    .spyOn(deliveryAPI, "get")
    .mockResolvedValueOnce({ status: "processing" } as Delivery)
    .mockResolvedValueOnce({
      status: "succeeded",
      device_status: "enqueued",
    } as Delivery)
    .mockResolvedValueOnce({
      status: "succeeded",
      device_status: "received",
    } as Delivery)
    .mockResolvedValue({
      status: "succeeded",
      device_status: "read",
    } as Delivery);
  await act(async () => {
    render(dialog("native", "notifyrelay", reload));
  });
  expect(steps()).toHaveLength(4);
  expect(screen.getByText("正在投递")).toBeVisible();
  expect(reload).not.toHaveBeenCalled();

  vi.mocked(channelAPI.health).mockResolvedValue({ status: "healthy" });
  await advance();
  expect(screen.getByText("正常")).toBeVisible();
  expect(screen.getByText("已入箱，等待设备确认")).toBeVisible();
  expect(steps()[2]).toHaveAttribute("data-state", "active");
  expect(reload).toHaveBeenCalledOnce();
  await advance();
  expect(steps()[2]).toHaveAttribute("data-state", "done");
  expect(steps()[3]).toHaveAttribute("data-state", "upcoming");
  await advance(125000);
  expect(screen.getByText("设备已读")).toBeVisible();
  expect(steps()[3]).toHaveAttribute("data-state", "done");
  expect(get).toHaveBeenCalledTimes(4);
  expect(channelAPI.health).toHaveBeenCalledTimes(2);
  expect(reload).toHaveBeenCalledOnce();
  expect(screen.queryByText(/已停止自动刷新/)).toBeNull();
});

it("读取失败时保留重试信息，恢复并投递成功后清除旧错误和轮询", async () => {
  const get = vi
    .spyOn(deliveryAPI, "get")
    .mockResolvedValueOnce({
      status: "retry",
      attempt_count: 1,
      max_attempts: 3,
      available_at: "2026-12-31T12:34:56Z",
      last_error_code: "RATE_LIMIT",
    } as Delivery)
    .mockRejectedValueOnce(new Error("offline"))
    .mockResolvedValue({
      status: "succeeded",
      last_error_code: "OK",
    } as Delivery);
  await act(async () => {
    render(dialog("test/1"));
  });
  expect(steps()).toHaveLength(3);
  expect(steps()[1]).toHaveAttribute("data-state", "retry");
  expect(screen.getByText(/尝试次数 1\/3/)).toBeVisible();
  expect(screen.getByText(/下次重试/)).toBeVisible();
  expect(screen.getByRole("link", { name: "投递详情" })).toHaveAttribute(
    "href",
    "/deliveries?detail=test%2F1",
  );
  await advance();
  expect(screen.getByText("暂时无法读取进度")).toBeVisible();
  expect(screen.getByText("RATE_LIMIT")).toBeVisible();
  await advance(6000);
  expect(screen.getByText("投递成功")).toBeVisible();
  expect(screen.queryByText(/暂时无法读取进度|RATE_LIMIT|OK/)).toBeNull();
  expect(steps()[2]).toHaveAttribute("data-state", "done");
  expect(get).toHaveBeenCalledTimes(3);
});

it.each([
  ["dead", undefined, "投递失败", "failed", 1],
  ["skipped", undefined, "已跳过", "stopped", 0],
  ["cancelled", undefined, "已取消", "stopped", 0],
  ["succeeded", "expired", "已过期", "expired", 2],
  ["succeeded", "cancelled", "已取消", "stopped", 2],
] as const)(
  "在 %s / %s 对应的阶段停止，后续节点保持未完成",
  async (status, device_status, text, state, index) => {
    const get = vi.spyOn(deliveryAPI, "get").mockResolvedValue({
      status,
      device_status,
      attempt_count: index === 0 ? 0 : 1,
    } as Delivery);
    await act(async () => {
      render(dialog("test", "notifyrelay"));
    });
    await advance(5000);
    expect(screen.getByText(text)).toBeVisible();
    expect(steps()[index]).toHaveAttribute("data-state", state);
    expect(steps()[index + 1]).toHaveAttribute("data-state", "upcoming");
    expect(get).toHaveBeenCalledOnce();
  },
);

it("两分钟后中止在途请求，重新测试或关闭时丢弃旧结果", async () => {
  let finish!: (delivery: Delivery) => void;
  const get = vi
    .spyOn(deliveryAPI, "get")
    .mockResolvedValueOnce({ status: "processing" } as Delivery)
    .mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finish = resolve;
        }),
    )
    .mockResolvedValue({ status: "pending" } as Delivery);
  const view = render(dialog("first"));
  await advance(0);
  await advance(120000);
  expect(get.mock.calls[1][1]?.aborted).toBe(true);
  expect(screen.getByText(/已停止自动刷新/)).toBeVisible();
  expect(screen.getByText("正在投递")).toBeVisible();
  await act(async () => {
    view.rerender(dialog("second"));
  });
  await act(async () => {
    finish({ status: "succeeded" } as Delivery);
  });
  expect(screen.queryByText(/已停止自动刷新|投递成功/)).toBeNull();
  expect(screen.getByText("等待投递")).toBeVisible();
  view.unmount();
  await advance();
  expect(get).toHaveBeenCalledTimes(3);
  expect(get.mock.calls[2][1]?.aborted).toBe(true);
});
