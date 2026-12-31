import { describe, expect, it, vi, beforeEach } from "vitest";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { App } from "./App";
import {
  describeRatePerSecond,
  displayStatus,
  formatBytes,
  formatRatio,
  formatRatePerSecond,
  shortRateInterval,
  statusTone,
} from "./lib/format";

describe("format utilities", () => {
  it("无结果和极低失败率不会显示成全部成功", () => {
    expect(formatRatio(0, 0)).toBe("—");
    expect(formatRatio(1, 10000)).toBe("<1%");
    expect(formatRatio(9999, 10000)).toBe(">99%");
    expect(formatRatio(10, 10)).toBe("100%");
  });

  it("formats byte sizes with tabular precision", () => {
    expect(formatBytes(512)).toBe("512 B");
    expect(formatBytes(1024)).toBe("1.0 KiB");
    expect(formatBytes(1024 * 1024 * 2.5)).toBe("2.5 MiB");
  });

  it("maps statuses to Chinese labels and semantic tones", () => {
    expect(displayStatus("succeeded")).toBe("成功");
    expect(statusTone("succeeded")).toBe("success");
    expect(statusTone("retry")).toBe("warning");
    expect(statusTone("dead")).toBe("danger");
    expect(statusTone("processing")).toBe("info");
    expect(statusTone("archived")).toBe("neutral");
  });

  it("formats fractional and integer rates per second clearly", () => {
    expect(formatRatePerSecond(0.25)).toBe("0.25 次/秒");
    expect(shortRateInterval(0.25)).toBe("每 4 秒 1 次");
    expect(describeRatePerSecond(0.25)).toBe("每 4 秒 1 次（15 次/分）");
    expect(shortRateInterval(1)).toBe("");
    expect(describeRatePerSecond(1)).toBe("每秒 1 次（60 次/分）");
    expect(describeRatePerSecond(100)).toBe("每秒 100 次");
  });
});

describe("App authentication gate", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  it("renders LoginPage when setup is complete and unauthenticated", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      const url = String(input);
      if (url.endsWith("/setup/status")) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              data: { available: false, requires_token: false },
              request_id: "r1",
            }),
            { status: 200 },
          ),
        );
      }
      if (url.endsWith("/auth/login-config")) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              data: { turnstile_enabled: false, turnstile_site_key: "" },
              request_id: "r2",
            }),
            { status: 200 },
          ),
        );
      }
      return Promise.resolve(
        new Response(
          JSON.stringify({
            error: { code: "UNAUTHORIZED", message: "未登录" },
            request_id: "r3",
          }),
          { status: 401 },
        ),
      );
    });

    render(<App />);
    await waitFor(() => {
      expect(screen.getByText("登录 NotifyRelay")).toBeInTheDocument();
    });
  });

  it("登录配置请求失败时沿用首屏文案", async () => {
    const title = document.createElement("title");
    title.dataset.custom = "";
    title.textContent = "星云通知";
    const meta = document.createElement("meta");
    meta.name = "description";
    meta.dataset.custom = "";
    meta.content = "研发 & 运维";
    document.head.prepend(title, meta);
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) =>
      String(input).endsWith("/setup/status")
        ? Response.json({ data: { available: false } })
        : new Response("{}", { status: 503 }),
    );
    try {
      render(<App />);
      expect(screen.getByText("正在加载 星云通知…")).toBeInTheDocument();
      await screen.findByText("登录 星云通知");
      expect(document.title).toBe("星云通知");
      expect(meta.content).toBe("研发 & 运维");
      expect(screen.getByText(meta.content)).toBeInTheDocument();
    } finally {
      title.remove();
      meta.remove();
    }
  });

  it.each(["", "星云通知"])("首次初始化读取公开网站设置 %s", async (title) => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) =>
      Response.json({
        data: String(input).endsWith("/setup/status")
          ? { available: true, requires_token: true }
          : { site_title: title, site_description: "运维告警" },
      }),
    );
    render(<App />);
    expect(
      await screen.findByText("初始化 " + (title || "NotifyRelay")),
    ).toBeInTheDocument();
    expect(screen.getByText("运维告警")).toBeInTheDocument();
    expect(screen.getByLabelText("初始化令牌")).toBeInTheDocument();
    expect(document.title).toBe(title || "NotifyRelay 控制台");
  });

  it("显示侧栏版本，收起时不会弹出展开期间悬停过的菜单提示", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      const url = String(input);
      if (url.endsWith("/setup/status")) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              data: { available: false, requires_token: false },
              request_id: "r1",
            }),
            { status: 200 },
          ),
        );
      }
      if (url.endsWith("/auth/login-config")) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              data: { turnstile_enabled: false, turnstile_site_key: "" },
              request_id: "r2",
            }),
            { status: 200 },
          ),
        );
      }
      if (url.endsWith("/auth/me")) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              data: {
                user: { id: "u1", username: "admin" },
                build_info: {
                  version: "v1.2.3",
                  commit: "010d23d4567890abcdef",
                  build_time: "2026-12-16T17:24:00Z",
                  go_version: "go1.27.5",
                  sqlite_version: "3.49.0",
                },
              },
              request_id: "r3",
            }),
            { status: 200 },
          ),
        );
      }
      return Promise.resolve(
        new Response(
          JSON.stringify({
            error: { code: "NOT_FOUND", message: "not mocked" },
            request_id: "r4",
          }),
          { status: 404 },
        ),
      );
    });

    render(<App />);
    await waitFor(() => {
      expect(screen.getByTestId("sidebar-version")).toHaveTextContent("v1.2.3");
    });

    const active = screen.getByRole("link", { current: "page" });
    const toggle = screen.getByRole("button", { name: "收起导航" });
    const channels = screen.getByRole("link", { name: "通知通道" });
    vi.useFakeTimers();
    try {
      for (const link of [active, channels]) {
        fireEvent.pointerMove(link, { pointerType: "mouse" });
        act(() => {
          vi.advanceTimersByTime(250);
        });
        fireEvent.pointerLeave(link);
      }
    } finally {
      vi.useRealTimers();
    }
    fireEvent.click(toggle);
    expect(screen.queryAllByRole("tooltip")).toHaveLength(0);
    fireEvent.focus(channels);
    expect(screen.getByRole("tooltip")).toHaveTextContent("通知通道");
    fireEvent.blur(channels);
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByRole("link", { current: "page" })).toBe(active);
    expect(active).toHaveAccessibleName("概览");
    expect(active).not.toHaveClass("hover:bg-gray-100");
    expect(channels).toHaveClass("hover:bg-gray-100");
    expect(
      screen.getByRole("button", { name: "本地实例，版本 v1.2.3" }),
    ).toBeInTheDocument();
  });

  it("renders dev version with short commit in the sidebar footer", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      const url = String(input);
      if (url.endsWith("/setup/status")) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              data: { available: false, requires_token: false },
              request_id: "r1",
            }),
            { status: 200 },
          ),
        );
      }
      if (url.endsWith("/auth/login-config")) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              data: { turnstile_enabled: false, turnstile_site_key: "" },
              request_id: "r2",
            }),
            { status: 200 },
          ),
        );
      }
      if (url.endsWith("/auth/me")) {
        return Promise.resolve(
          new Response(
            JSON.stringify({
              data: {
                user: { id: "u1", username: "admin" },
                build_info: {
                  version: "dev",
                  commit: "010d23d45678",
                  build_time: "unknown",
                  go_version: "go1.27.5",
                  sqlite_version: "3.49.0",
                },
              },
              request_id: "r3",
            }),
            { status: 200 },
          ),
        );
      }
      return Promise.resolve(
        new Response(
          JSON.stringify({
            error: { code: "NOT_FOUND", message: "not mocked" },
            request_id: "r4",
          }),
          { status: 404 },
        ),
      );
    });

    render(<App />);
    await waitFor(() => {
      expect(screen.getByTestId("sidebar-version")).toHaveTextContent(
        "dev · 010d23d",
      );
    });
  });
});
