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
const checked: api.UpdateStatus = {
  ...status,
  stage: "idle",
  task_id: undefined,
  target_version: undefined,
  checked_at: 1780000000000,
  notes: "新增通知设置",
};
afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});
it("有更新时在顶部直接显示新旧版本并展开更新内容", async () => {
  vi.spyOn(api, "updates").mockResolvedValue(checked);
  render(<UpdateDialog close={vi.fn()} />);
  const summary = await screen.findByRole("status", { name: "系统更新状态" });
  expect(summary).toHaveTextContent("发现新版本 v1.1.0");
  expect(summary).toHaveTextContent("当前版本 v1.0.0");
  expect(screen.getByText("新增通知设置")).toBeVisible();
  expect(screen.getByText("下载更新")).toBeEnabled();
  fireEvent.click(screen.getByRole("button", { name: "更新内容" }));
  expect(screen.queryByText("新增通知设置")).toBeNull();
});

it("已是最新版本时折叠发布说明，检查失败后明确区分上次成功的结果", async () => {
  const latest = { ...checked, current_version: "v1.1.0", available: false };
  const invoke = vi.spyOn(api, "updates").mockResolvedValue(latest);
  render(<UpdateDialog close={vi.fn()} />);
  const summary = await screen.findByRole("status", { name: "系统更新状态" });
  expect(summary).toHaveTextContent("已是最新版本");
  expect(screen.queryByText("新增通知设置")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "此版本更新内容" }));
  expect(screen.getByText("新增通知设置")).toBeVisible();

  invoke.mockResolvedValue({ ...latest, check_error: "连接超时" });
  fireEvent.click(screen.getByText("检查更新"));
  expect(await screen.findByRole("alert")).toHaveTextContent("连接超时");
  expect(summary).toHaveTextContent("检查更新失败");
  expect(summary).toHaveTextContent("上次检查结果 · 最新正式版 v1.1.0");
  expect(summary).not.toHaveTextContent("已是最新版本");
  expect(screen.getByText("新增通知设置")).toBeVisible();
});

it.each(["success", "idle"])(
  "系统更新结束后重新打开弹窗隐藏历史过程（%s）",
  async (stage) => {
    const success = stage === "success";
    vi.spyOn(api, "updates").mockResolvedValue({
      ...checked,
      stage,
      current_version: success ? "v1.1.0" : "v1.0.0",
      available: !success,
      timeline: {
        task_id: "one",
        target_version: "v1.1.0",
        steps: [
          { stage: "verifying", at: 1000, result: "success" },
          success
            ? { stage: "success", at: 2000, result: "success" }
            : { stage: "downloading", at: 2000, result: "cancelled" },
        ],
      },
    });
    render(<UpdateDialog close={vi.fn()} />);
    const summary = await screen.findByRole("status", { name: "系统更新状态" });
    expect(summary).toHaveTextContent(success ? "已是最新版本" : "发现新版本");
    expect(screen.queryByRole("region", { name: "更新过程" })).toBeNull();
    expect(screen.queryByText("更新成功")).toBeNull();
    expect(screen.getByText("检查更新")).toBeEnabled();
  },
);

it("系统回滚后保留更新步骤和原因", async () => {
  const error = "服务启动超时";
  vi.spyOn(api, "updates").mockResolvedValue({
    ...status,
    stage: "rolled_back",
    error,
    timeline: {
      task_id: "one",
      target_version: "v1.1.0",
      steps: [
        { stage: "ready", at: 1000, result: "success" },
        { stage: "rolled_back", at: 2000, result: "rolled_back", error },
      ],
    },
  });
  render(<UpdateDialog close={vi.fn()} />);
  const process = await screen.findByRole("region", { name: "更新过程" });
  expect(process).toHaveTextContent("已回退到上一个版本");
  expect(screen.getByRole("alert")).toHaveTextContent(error);
});

it("独立节点仍能查看成功记录", async () => {
  vi.spyOn(api, "updates").mockResolvedValue({
    ...status,
    stage: "success",
    current_version: "v1.1.0",
    available: false,
    timeline: {
      task_id: "one",
      target_version: "v1.1.0",
      steps: [{ stage: "success", at: 2000, result: "success" }],
    },
  });
  render(<UpdateDialog id="node-A" close={vi.fn()} />);
  expect(
    await screen.findByRole("region", { name: "更新过程" }),
  ).toHaveTextContent("更新成功");
});

it("尚未检查时不误报最新，手动检查期间立即反馈进度", async () => {
  const invoke = vi.spyOn(api, "updates").mockResolvedValue({
    ...checked,
    checked_at: undefined,
    latest_version: undefined,
    available: false,
  });
  render(<UpdateDialog close={vi.fn()} />);
  expect(await screen.findByText("尚未检查更新")).toBeVisible();
  invoke.mockResolvedValue(checked);
  fireEvent.click(screen.getByText("检查更新"));
  expect(screen.getByText("正在检查更新…")).toBeVisible();
  expect(screen.getByText("检查更新")).toBeDisabled();
  expect(await screen.findByText("发现新版本")).toBeVisible();
  expect(screen.getByText("新增通知设置")).toBeVisible();
});

it("待重启时优先显示已校验的目标版本，确认后直接聚焦密码框", async () => {
  vi.spyOn(api, "updates").mockResolvedValue({
    ...status,
    latest_version: "v1.2.0",
    checking: true,
    notes: "另一个版本的说明",
    timeline: {
      task_id: "one",
      target_version: "v1.1.0",
      steps: [{ stage: "ready", at: 1000, result: "success" }],
    },
  });
  render(<UpdateDialog close={vi.fn()} />);
  const summary = await screen.findByRole("status", { name: "系统更新状态" });
  expect(summary).toHaveTextContent("更新已就绪，等待重启");
  expect(summary).toHaveTextContent("v1.1.0");
  expect(screen.getByRole("region", { name: "更新过程" })).toBeVisible();
  expect(screen.queryByText("另一个版本的说明")).toBeNull();
  fireEvent.click(screen.getByText("立即重启"));
  expect(screen.getByLabelText("管理员密码")).toHaveFocus();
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
  expect(
    screen.getByRole("status", { name: "系统更新状态" }),
  ).toHaveTextContent("正在下载 v1.1.0");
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
