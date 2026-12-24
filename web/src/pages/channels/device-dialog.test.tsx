import { afterEach, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { deviceAPI, type Channel, type DeviceStatus } from "@/api/channels";
import { managementAPI } from "@/api/management";
import { DeviceDialog } from "./device-dialog";

const channel = { id: "mobile", name: "值班手机" } as Channel;
const status: DeviceStatus = {
  enabled: true,
  online: false,
  paired: false,
  name: "",
  network: "",
  version: "",
  os: "",
  last_activity: 0,
  heartbeat_seconds: 0,
  pending: 0,
  pair_until: 0,
};
afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
});

it.each(["paired", "disabled"])(
  "keeps secrets out of visible text and removes the QR when %s",
  async (state) => {
    vi.useFakeTimers();
    const expires = Date.now() + 300000;
    vi.spyOn(deviceAPI, "status")
      .mockResolvedValueOnce(status)
      .mockResolvedValueOnce({ ...status, pair_until: expires })
      .mockResolvedValue(
        state === "paired"
          ? {
              ...status,
              paired: true,
              online: true,
              name: "Android",
              tls_version: "TLS 1.3",
            }
          : { ...status, enabled: false, pair_until: expires },
      );
    vi.spyOn(managementAPI, "reauth").mockResolvedValue({
      token: "reauth",
      expires_in_seconds: 60,
    });
    const pair = vi.spyOn(deviceAPI, "pair").mockResolvedValue({
      version: 2,
      server_spki_sha256: "test-fingerprint",
      address: "example.org:26549",
      secret: "sensitive-test-seed",
      device_id: "device",
      expires_at: expires,
    });
    await act(async () => {
      render(<DeviceDialog channel={channel} onClose={vi.fn()} />);
    });
    fireEvent.change(screen.getByLabelText("管理员密码"), {
      target: { value: "password" },
    });
    await act(async () => {
      fireEvent.click(screen.getByText("生成配对码"));
    });
    expect(pair).toHaveBeenCalledWith("mobile", "reauth");
    expect(screen.getByTitle("设备配对二维码")).toBeTruthy();
    expect(document.body.textContent).not.toContain("sensitive-test-seed");
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3100);
    });
    expect(screen.queryByTitle("设备配对二维码")).toBeNull();
    if (state === "paired") {
      expect(screen.getByText("在线")).toBeTruthy();
      expect(screen.getByText("TLS 1.3")).toBeTruthy();
    } else {
      expect(screen.queryByText("生成配对码")).toBeNull();
      expect(screen.getByRole("link").getAttribute("href")).toBe(
        "/settings#push-settings",
      );
    }
  },
);

it("keeps the revocation password during status polling and uses a fresh reauth token", async () => {
  vi.useFakeTimers();
  vi.spyOn(deviceAPI, "status").mockResolvedValue({ ...status, paired: true });
  vi.spyOn(managementAPI, "reauth").mockResolvedValue({
    token: "fresh",
    expires_in_seconds: 60,
  });
  const revoke = vi
    .spyOn(deviceAPI, "action")
    .mockResolvedValue({ updated: true });
  const close = vi.fn();
  await act(async () => {
    render(<DeviceDialog channel={channel} onClose={close} />);
  });
  fireEvent.click(screen.getByText("解除绑定"));
  fireEvent.change(screen.getByLabelText("管理员密码"), {
    target: { value: "password" },
  });
  await act(async () => {
    await vi.advanceTimersByTimeAsync(3200);
  });
  await act(async () => {
    fireEvent.click(screen.getByText("确认解绑"));
  });
  expect(revoke).toHaveBeenCalledWith("mobile", "revoke", "fresh");
  expect(close).toHaveBeenCalledOnce();
});
