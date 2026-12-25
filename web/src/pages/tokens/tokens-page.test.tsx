import { describe, expect, it, vi, beforeEach } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { ConfirmProvider } from "@/contexts/confirm";
import { TokensPage } from "./tokens-page";

function jsonResponse(data: unknown, status = 200) {
  return new Response(JSON.stringify({ data, request_id: "req-1" }), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

describe("TokensPage", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    window.localStorage.clear();
    window.sessionStorage.clear();
  });

  it("返回页面时恢复上次的标签页、消息接口和版本，手动切回令牌列表也会保留", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async () =>
      jsonResponse({ items: [], vault_initialized: true }),
    );
    const page = () =>
      render(
        <ConfirmProvider>
          <TokensPage />
        </ConfirmProvider>,
      );
    const selectTab = (name: string) =>
      fireEvent.mouseDown(screen.getByRole("tab", { name }), { button: 0 });
    const first = page();
    selectTab("API 调用与调试");
    fireEvent.click(screen.getByRole("button", { name: /发送单条消息/ }));
    fireEvent.change(screen.getByLabelText("API 版本"), {
      target: { value: "v1" },
    });
    first.unmount();
    window.sessionStorage.clear();

    const second = page();
    expect(screen.getByRole("tab", { name: "API 调用与调试" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.getByLabelText("API 版本")).toHaveValue("v1");
    expect(
      screen.getByRole("button", { name: /发送单条消息/ }),
    ).toHaveAttribute("aria-current", "true");
    expect(screen.queryByRole("dialog")).toBeNull();
    selectTab("访问令牌");
    second.unmount();

    const third = page();
    expect(screen.getByRole("tab", { name: "访问令牌" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    selectTab("API 调用与调试");
    expect(
      await screen.findByRole("heading", { name: "发送单条消息" }),
    ).toBeVisible();
    third.unmount();
  });

  it("unlocks once, reveals multiple tokens, and clears secrets on lock", async () => {
    const fetchMock = vi
      .spyOn(globalThis, "fetch")
      .mockImplementation((input, init) => {
        const url = String(input);
        const method = (init?.method ?? "GET").toUpperCase();
        if (url.endsWith("/api-tokens") && method === "GET") {
          return Promise.resolve(
            jsonResponse({
              vault_initialized: true,
              reveal_ttl_seconds: 120,
              items: [
                {
                  id: "tok-1",
                  name: "CI Token",
                  prefix: "nr_live_aaa",
                  scopes: ["messages:send"],
                  allowed_channel_ids: [],
                  default_route_key: "",
                  reject_if_no_route: false,
                  rate_per_second: 100,
                  burst: 200,
                  enabled: true,
                  revealable: true,
                  expires_at: null,
                  last_used_at: null,
                  created_at: "2026-08-01T00:00:00Z",
                  updated_at: "2026-08-01T00:00:00Z",
                  revoked_at: null,
                },
                {
                  id: "tok-2",
                  name: "Deploy Token",
                  prefix: "nr_live_bbb",
                  scopes: ["messages:send"],
                  allowed_channel_ids: [],
                  default_route_key: "",
                  reject_if_no_route: false,
                  rate_per_second: 100,
                  burst: 200,
                  enabled: true,
                  revealable: true,
                  expires_at: null,
                  last_used_at: null,
                  created_at: "2026-08-01T00:00:00Z",
                  updated_at: "2026-08-01T00:00:00Z",
                  revoked_at: null,
                },
                {
                  id: "tok-legacy",
                  name: "Legacy Token",
                  prefix: "nr_live_old",
                  scopes: ["messages:send"],
                  allowed_channel_ids: [],
                  default_route_key: "",
                  reject_if_no_route: false,
                  rate_per_second: 100,
                  burst: 200,
                  enabled: true,
                  revealable: false,
                  expires_at: null,
                  last_used_at: null,
                  created_at: "2026-08-01T00:00:00Z",
                  updated_at: "2026-08-01T00:00:00Z",
                  revoked_at: null,
                },
              ],
            }),
          );
        }
        if (url.endsWith("/channels") && method === "GET") {
          return Promise.resolve(jsonResponse({ items: [] }));
        }
        if (url.endsWith("/api-tokens/unlock") && method === "POST") {
          return Promise.resolve(
            jsonResponse({
              grant_token: "grant-xyz",
              expires_at: new Date(Date.now() + 120_000).toISOString(),
              expires_in_seconds: 120,
            }),
          );
        }
        if (url.endsWith("/api-tokens/tok-1/reveal") && method === "POST") {
          return Promise.resolve(
            jsonResponse({
              id: "tok-1",
              prefix: "nr_live_aaa",
              token: "nr_live_aaa_full_secret_1",
              expires_at: new Date(Date.now() + 120_000).toISOString(),
            }),
          );
        }
        if (url.endsWith("/api-tokens/tok-2/reveal") && method === "POST") {
          return Promise.resolve(
            jsonResponse({
              id: "tok-2",
              prefix: "nr_live_bbb",
              token: "nr_live_bbb_full_secret_2",
              expires_at: new Date(Date.now() + 120_000).toISOString(),
            }),
          );
        }
        if (url.endsWith("/api-tokens/lock") && method === "POST") {
          return Promise.resolve(jsonResponse({ locked: true }));
        }
        return Promise.resolve(jsonResponse({}));
      });

    render(
      <ConfirmProvider>
        <TokensPage />
      </ConfirmProvider>,
    );

    await waitFor(() => {
      expect(screen.getByText("CI Token")).toBeInTheDocument();
    });

    // Legacy token cannot be revealed.
    expect(
      screen.getByRole("button", { name: "查看 Legacy Token 密钥" }),
    ).toBeDisabled();

    // Clicking reveal on first token opens password dialog.
    fireEvent.click(screen.getByRole("button", { name: "查看 CI Token 密钥" }));
    const passwordInput = await screen.findByLabelText("管理员密码");
    fireEvent.change(passwordInput, {
      target: { value: "correct horse battery" },
    });
    fireEvent.click(screen.getByRole("button", { name: "验证并解锁" }));

    // First token is revealed automatically and unlock banner appears.
    await waitFor(() => {
      expect(screen.getByText("nr_live_aaa_full_secret_1")).toBeInTheDocument();
      expect(screen.getByText(/已解锁令牌查看/)).toBeInTheDocument();
    });

    // Clicking reveal on second token succeeds immediately without prompting password again.
    fireEvent.click(
      screen.getByRole("button", { name: "查看 Deploy Token 密钥" }),
    );
    await waitFor(() => {
      expect(screen.getByText("nr_live_bbb_full_secret_2")).toBeInTheDocument();
    });

    const unlockCalls = fetchMock.mock.calls.filter(([u]) =>
      String(u).endsWith("/api-tokens/unlock"),
    );
    expect(unlockCalls).toHaveLength(1);

    // Manual lock clears all revealed secrets.
    fireEvent.click(screen.getByRole("button", { name: "立即锁定" }));
    await waitFor(() => {
      expect(
        screen.queryByText("nr_live_aaa_full_secret_1"),
      ).not.toBeInTheDocument();
      expect(
        screen.queryByText("nr_live_bbb_full_secret_2"),
      ).not.toBeInTheDocument();
    });
  });
});
