import { afterEach, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { channelAPI, deviceAPI, type DeviceRow } from "@/api/channels";
import { deliveryAPI, type Delivery } from "@/api/tokens-deliveries-digests";
import { DevicesPage } from "./devices-page";
import { DeviceDialog } from "./device-dialog";

const row: DeviceRow = {
  channel_id: "mobile",
  channel_name: "值班通道",
  channel_enabled: false,
  paired: true,
  online: true,
  heartbeat_seconds: 60,
  version: "1.0",
  name: "工作手机",
  os: "Android",
  network: "wifi",
  transport: "tcp",
  last_activity: 1,
  pending: 0,
  pair_until: 0,
  enabled: true,
};
afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
});

it("reads a single list and separates offline phones, unpaired channels and backlog", async () => {
  const list = vi
    .spyOn(deviceAPI, "list")
    .mockResolvedValue({
      tcp_listening: true,
      ws_listening: false,
      items: [
        row,
        {
          ...row,
          channel_id: "b",
          channel_name: "备用通道",
          name: "备用机",
          online: false,
          pending: 8,
        },
        {
          ...row,
          channel_id: "c",
          channel_name: "新通道",
          name: "",
          online: false,
          paired: false,
        },
      ],
    });
  const status = vi.spyOn(deviceAPI, "status");
  render(
    <MemoryRouter>
      <DevicesPage />
    </MemoryRouter>,
  );
  await screen.findAllByText("值班通道");
  fireEvent.click(screen.getByRole("button", { name: "离线" }));
  expect(screen.queryByText("值班通道")).toBeNull();
  expect(screen.queryByText("新通道")).toBeNull();
  expect(screen.getAllByText("备用通道").length).toBeGreaterThan(0);
  fireEvent.click(screen.getByRole("button", { name: "有积压" }));
  fireEvent.change(screen.getByLabelText("搜索客户端"), {
    target: { value: "工作手机" },
  });
  expect(screen.getByText("没有匹配的设备")).toBeTruthy();
  expect(list).toHaveBeenCalledOnce();
  expect(status).not.toHaveBeenCalled();
});

it("distinguishes queued tests from device confirmation and keeps enablement explicit", async () => {
  vi.useFakeTimers();
  vi.spyOn(deviceAPI, "status").mockResolvedValue({
    ...row,
    events: [
      {
        at: 1,
        stage: "auth",
        duration_ms: 34,
        transport: "tcp",
        trace: "abcdef",
        verified: false,
        result: "closed",
      },
    ],
  });
  const action = vi
    .spyOn(channelAPI, "action")
    .mockResolvedValue({ delivery_id: "delivery-1" });
  const delivery = vi
    .spyOn(deliveryAPI, "get")
    .mockResolvedValueOnce({ device_status: "enqueued" } as Delivery)
    .mockResolvedValueOnce({ device_status: "received" } as Delivery)
    .mockResolvedValue({ device_status: "read" } as Delivery);
  await act(async () => {
    render(
      <DeviceDialog
        channel={{ name: row.channel_name, id: row.channel_id }}
        onClose={vi.fn()}
      />,
    );
  });
  expect(screen.getByText(/未验证的连接尝试/)).toBeTruthy();
  await act(async () => {
    fireEvent.click(screen.getByText("测试发送"));
  });
  expect(screen.getByText(/已入箱，等待手机确认/)).toBeTruthy();
  await act(async () => {
    await vi.advanceTimersByTimeAsync(2100);
  });
  expect(screen.getByText(/手机已接收/)).toBeTruthy();
  await act(async () => {
    await vi.advanceTimersByTimeAsync(5000);
  });
  expect(screen.getByText(/手机已读/)).toBeTruthy();
  expect(delivery).toHaveBeenCalledTimes(3);
  expect(action).toHaveBeenCalledOnce();
  await act(async () => {
    fireEvent.click(screen.getByText("启用通道"));
  });
  expect(action).toHaveBeenLastCalledWith("mobile", "enable");
});
