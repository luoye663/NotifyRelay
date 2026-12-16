import { describe, expect, it, vi, beforeEach } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import { App } from "./App";
import {
  describeRatePerSecond,
  displayStatus,
  formatBytes,
  formatRatePerSecond,
  shortRateInterval,
  statusTone,
} from "./lib/format";

describe("format utilities", () => {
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

  it("renders SetupPage on first run", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(
        JSON.stringify({
          data: { available: true, requires_token: true },
          request_id: "r1",
        }),
        { status: 200 },
      ),
    );

    render(<App />);
    await waitFor(() => {
      expect(screen.getByText("初始化 NotifyRelay")).toBeInTheDocument();
      expect(screen.getByLabelText("初始化令牌")).toBeInTheDocument();
    });
  });
});
