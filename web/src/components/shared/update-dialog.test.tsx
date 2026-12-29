import { afterEach, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import * as api from "@/api/updates";
import { managementAPI } from "@/api/management";
import { UpdateDialog } from "./update-dialog";
const status: api.UpdateStatus = {
  stage: "ready",
  task_id: "one",
  target_version: "v1.1.0",
  latest_version: "v1.1.0",
  current_version: "v1.0.0",
  base_version: "v1.0.0",
  platform: "linux/amd64",
  available: true,
  total_bytes: 100,
  downloaded_bytes: 100,
  speed_bytes_per_second: 0,
};
afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});
it("校验完成后仍需显式确认，重启只针对选中的节点", async () => {
  const invoke = vi.spyOn(api, "updates").mockResolvedValue(status);
  vi.spyOn(managementAPI, "reauth").mockResolvedValue({
    token: "grant",
    expires_in_seconds: 300,
  });
  render(<UpdateDialog id="node-A" name="独立节点" close={vi.fn()} />);
  fireEvent.click(await screen.findByText("重启节点"));
  expect(invoke).toHaveBeenCalledTimes(1);
  fireEvent.change(screen.getByLabelText("管理员密码"), {
    target: { value: "password" },
  });
  await act(async () => {
    fireEvent.click(screen.getByText("确认重启"));
  });
  expect(invoke).toHaveBeenCalledWith("node-A", "restart", status, "grant");
});
it("主服务版本变化后禁止启动已过期的节点程序", async () => {
  vi.spyOn(api, "updates").mockResolvedValue({
    ...status,
    latest_version: "v1.2.0",
  });
  render(<UpdateDialog id="node-B" close={vi.fn()} />);
  expect(await screen.findByText(/主服务版本已变化/)).toBeTruthy();
  expect(screen.queryByText("重启节点")).toBeNull();
});
it("发布内容仅允许安全链接，后台下载无需打开弹窗", async () => {
  const invoke = vi.spyOn(api, "updates").mockResolvedValue({
    ...status,
    stage: "downloading",
    downloaded_bytes: 42,
    notes:
      "## 日志\n<img src=x> [打开](javascript:alert(1)) [安全](https://example.org)",
  });
  const close = vi.fn();
  render(<UpdateDialog close={close} />);
  expect(await screen.findByText("42%")).toBeTruthy();
  expect(document.querySelector("img")).toBeNull();
  expect(screen.getByText("安全").getAttribute("href")).toBe(
    "https://example.org",
  );
  expect(document.querySelector('a[href^="javascript:"]')).toBeNull();
  fireEvent.click(screen.getByText("后台下载"));
  expect(close).toHaveBeenCalled();
  expect(invoke).toHaveBeenCalledTimes(1);
});
it("后台自检失败后重新打开弹窗，完整显示过程和失败原因，重试后仅显示新任务", async () => {
  const steps: api.UpdateStep[] = [
    { stage: "verifying", at: 1000, result: "success" },
    { stage: "downloading", at: 2000, result: "success" },
    { stage: "checksum", at: 3000, result: "success" },
    { stage: "extracting", at: 4000, result: "success" },
    { stage: "version_check", at: 5000, result: "running" },
  ];
  const timeline = { task_id: "one", target_version: "v1.1.0", steps };
  const invoke = vi.spyOn(api, "updates").mockResolvedValue({
    ...status,
    stage: "version_check",
    timeline,
  });
  const first = render(<UpdateDialog close={vi.fn()} />);
  expect(await screen.findByText("取消下载")).toBeEnabled();
  expect(screen.queryByText("下载更新")).toBeNull();
  first.unmount();

  const error = "当前 CPU 不支持更新程序所需的指令集（SIGILL）";
  invoke.mockResolvedValue({
    ...status,
    stage: "failed",
    error,
    notes: "新版本说明",
    timeline: {
      ...timeline,
      steps: [...steps.slice(0, -1), { ...steps[4], result: "failed", error }],
    },
  });
  render(<UpdateDialog close={vi.fn()} />);
  const process = await screen.findByRole("region", { name: "更新过程" });
  expect(screen.getByText("新版本说明")).toBeInTheDocument();
  const rows = within(process).getAllByRole("listitem");
  expect(rows).toHaveLength(5);
  expect(rows[0]).toHaveTextContent("验证发布签名");
  expect(rows[4]).toHaveTextContent("验证程序版本");
  expect(screen.getByRole("alert")).toHaveTextContent(error);

  invoke.mockResolvedValue({
    ...status,
    stage: "downloading",
    task_id: "two",
    downloaded_bytes: 30,
    timeline: {
      ...timeline,
      task_id: "two",
      steps: [steps[0], { ...steps[1], result: "running" }],
    },
  });
  fireEvent.click(screen.getByText("下载更新"));
  expect(await screen.findByText("30%")).toBeInTheDocument();
  expect(screen.getAllByRole("listitem")).toHaveLength(2);
  expect(screen.queryByRole("alert")).toBeNull();
});

it.each([true, false])(
  "等待五秒后探测主服务，只有目标版本就绪才解除离开提醒并重载（回退 %s）",
  async (rollback) => {
    vi.useFakeTimers();
    const invoke = vi.spyOn(api, "updates").mockResolvedValue(status);
    const reload = vi.fn();
    const confirm = vi.fn().mockResolvedValue(true);
    vi.spyOn(managementAPI, "reauth").mockResolvedValue({
      token: "grant",
      expires_in_seconds: 300,
    });
    const fetch = vi.fn().mockResolvedValue({ ok: false });
    vi.stubGlobal("fetch", fetch);
    await act(async () => {
      render(
        <UpdateDialog
          close={vi.fn()}
          beforeRestart={confirm}
          reload={reload}
        />,
      );
    });
    fireEvent.click(screen.getByText("立即重启"));
    fireEvent.change(screen.getByLabelText("管理员密码"), {
      target: { value: "test" },
    });
    await act(async () => {
      fireEvent.click(screen.getByText("确认重启"));
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(4999);
    });
    expect(fetch).not.toHaveBeenCalled();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1001);
    });
    expect(fetch).toHaveBeenCalledTimes(2);
    expect(fetch).toHaveBeenCalledWith("/readyz", expect.anything());
    expect(confirm).toHaveBeenCalledOnce();
    expect(reload).not.toHaveBeenCalled();
    const version = rollback ? status.current_version : status.target_version;
    fetch.mockResolvedValueOnce({ ok: true }).mockResolvedValueOnce({
      ok: true,
      json: async () => ({ data: { build_info: { version } } }),
    });
    if (rollback)
      invoke.mockResolvedValue({
        ...status,
        stage: "rolled_back",
        error: "已恢复原版本",
      });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1000);
    });
    if (rollback) {
      expect(screen.getByText(/已恢复原版本/)).toBeTruthy();
      expect(reload).not.toHaveBeenCalled();
    } else {
      expect(reload).toHaveBeenCalledOnce();
    }
  },
);
