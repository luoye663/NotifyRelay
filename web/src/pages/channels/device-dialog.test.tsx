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

it("keeps a signed route update while paired and expires it even offline", async () => {
  vi.useFakeTimers();
  vi.spyOn(deviceAPI, "status").mockResolvedValue({
    ...status,
    paired: true,
    online: true,
    transport: "wss",
    inner_tls: false,
    transport_switches: 2,
  });
  vi.spyOn(managementAPI, "reauth").mockResolvedValue({
    token: "fresh",
    expires_in_seconds: 60,
  });
  const update = vi.spyOn(deviceAPI, "routes").mockResolvedValue({
    version: 3,
    kind: "routes",
    payload: "signed-config",
    mac: "test-mac",
    expires_at: Date.now() + 6000,
  });
  await act(async () => {
    render(<DeviceDialog channel={channel} onClose={vi.fn()} />);
  });
  expect(screen.getByText("仅 WSS 外层")).toBeTruthy();
  fireEvent.click(screen.getByText("更新连接配置"));
  fireEvent.change(screen.getByLabelText("管理员密码"), {
    target: { value: "password" },
  });
  await act(async () => {
    fireEvent.click(screen.getByText("生成更新码"));
  });
  expect(update).toHaveBeenCalledWith("mobile", "fresh");
  await act(async () => {
    await vi.advanceTimersByTimeAsync(3100);
  });
  expect(screen.getByTitle("连接配置更新二维码")).toBeTruthy();
  expect(document.body.textContent).not.toContain("signed-config");
  vi.mocked(deviceAPI.status).mockRejectedValue(new Error("offline"));
  await act(async () => {
    await vi.advanceTimersByTimeAsync(3000);
  });
  expect(screen.queryByTitle("连接配置更新二维码")).toBeNull();
});

it("copies only the V4 pairing payload on request and removes the action at expiry", async () => {
  vi.useFakeTimers();
  const payload = {
    version: 4 as const,
    master_url: "https://example.org",
    device_id: "ABCDEFGHIJKLMNOPQRSTUVWXYZ",
    expires_at: Date.now() + 2000,
    secret: "private-seed",
  };
  const writeText = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal(
    "navigator",
    Object.create(navigator, { clipboard: { value: { writeText } } }),
  );
  try {
    vi.spyOn(deviceAPI, "status").mockResolvedValue({
      ...status,
      pair_until: payload.expires_at,
    });
    vi.spyOn(managementAPI, "reauth").mockResolvedValue({
      token: "reauth",
      expires_in_seconds: 60,
    });
    vi.spyOn(deviceAPI, "pair").mockResolvedValue(payload);
    await act(async () => {
      render(<DeviceDialog channel={channel} onClose={vi.fn()} />);
    });
    fireEvent.change(screen.getByLabelText("管理员密码"), {
      target: { value: "password" },
    });
    await act(async () => {
      fireEvent.click(screen.getByText("生成配对码"));
    });
    expect(writeText).not.toHaveBeenCalled();
    await act(async () => {
      fireEvent.click(screen.getByText("复制配对码"));
    });
    expect(writeText).toHaveBeenCalledWith(JSON.stringify(payload));
    expect(document.body.textContent).not.toContain(payload.secret);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2100);
    });
    expect(screen.queryByText("复制配对码")).toBeNull();
  } finally {
    vi.unstubAllGlobals();
  }
});
