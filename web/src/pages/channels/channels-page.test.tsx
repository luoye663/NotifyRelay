import { act, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, expect, it, vi } from "vitest";
import { channelAPI, type Channel } from "@/api/channels";
import * as providers from "@/api/providers";
import { ConfirmProvider } from "@/contexts/confirm";
import { ChannelsPage } from "./channels-page";

afterEach(() => {
  vi.restoreAllMocks();
});

it("测试返回时保留新筛选结果，不打开旧通道的健康弹窗", async () => {
  vi.spyOn(providers, "listProviderTypes").mockResolvedValue([]);
  vi.spyOn(channelAPI, "list").mockResolvedValue(
    ["告警", "备用"].map(
      (name, i) =>
        ({
          name,
          id: String(i),
          enabled: !i,
          provider_type: "fake",
          rate_per_second: 1,
          health: { status: "healthy" },
        }) as Channel,
    ),
  );
  let finish!: (result: { delivery_id: string }) => void;
  vi.spyOn(channelAPI, "action").mockImplementation(
    () =>
      new Promise((resolve) => {
        finish = resolve;
      }),
  );
  render(
    <MemoryRouter initialEntries={["/channels?state=enabled"]}>
      <ConfirmProvider>
        <ChannelsPage />
      </ConfirmProvider>
    </MemoryRouter>,
  );
  fireEvent.click(await screen.findByRole("button", { name: "测试" }));
  fireEvent.change(screen.getByLabelText("通道状态"), {
    target: { value: "disabled" },
  });
  fireEvent.click(screen.getByRole("button", { name: "筛选" }));
  await screen.findByText("备用");
  await act(async () => finish({ delivery_id: "delayed" }));
  expect(screen.getByText("备用")).toBeVisible();
  expect(screen.queryByRole("dialog")).toBeNull();
});
