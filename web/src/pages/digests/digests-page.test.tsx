import { act, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, expect, it, vi } from "vitest";
import { digestAPI, type DigestBucket } from "@/api/tokens-deliveries-digests";
import { ConfirmProvider } from "@/contexts/confirm";
import { DigestsPage } from "./digests-page";

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

it("轮询失败时保留摘要并停用操作，切换筛选后不再展示旧记录", async () => {
  vi.useFakeTimers();
  const items = [
    {
      id: "a",
      aggregation_key: "生产告警",
      status: "open",
      channel_name: "邮件",
      window_start: "2026-01-01T00:00:00Z",
      window_end: "2026-01-01T00:05:00Z",
    } as DigestBucket,
  ];
  vi.spyOn(digestAPI, "list")
    .mockResolvedValueOnce({ items })
    .mockRejectedValueOnce(new Error("读取失败"))
    .mockResolvedValueOnce({ items })
    .mockRejectedValue(new Error("筛选失败"));
  await act(async () => {
    render(
      <MemoryRouter>
        <ConfirmProvider>
          <DigestsPage />
        </ConfirmProvider>
      </MemoryRouter>,
    );
  });
  await act(async () => {
    await vi.advanceTimersByTimeAsync(3000);
  });
  expect(screen.getByText("立即关闭")).toBeDisabled();
  await act(async () => {
    await vi.advanceTimersByTimeAsync(3000);
  });
  expect(screen.getByText("立即关闭")).toBeEnabled();
  await act(async () => {
    fireEvent.change(screen.getByRole("combobox"), {
      target: { value: "error" },
    });
  });
  expect(screen.getByText("筛选失败")).toBeVisible();
  expect(screen.queryByText("暂无摘要桶")).toBeNull();
  expect(screen.queryByText("生产告警")).toBeNull();
  expect(screen.queryByText("立即关闭")).toBeNull();
  vi.mocked(digestAPI.list).mockResolvedValueOnce({ items: [] });
  await act(async () => {
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
  });
  expect(digestAPI.list).toHaveBeenLastCalledWith(
    "error",
    expect.any(AbortSignal),
    false,
  );
  expect(screen.queryByText("筛选失败")).toBeNull();
  expect(screen.getByText("暂无摘要桶")).toBeVisible();
});
