import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { APIToken } from "../../tokens/api";
import TokensPage from "./TokensPage.vue";

const confirmAction = vi.hoisted(() => vi.fn());

vi.mock("../../utils/confirm", () => ({ confirmAction }));

function response(data: unknown) {
  return { ok: true, json: async () => ({ data, request_id: "test" }) };
}

function token(overrides: Partial<APIToken> = {}): APIToken {
  return {
    id: "token-1",
    name: "生产环境部署",
    prefix: "nr_live_abcd",
    scopes: ["messages:send", "messages:read:self"],
    allowed_channel_ids: [],
    default_route_key: "operations",
    reject_if_no_route: true,
    rate_per_second: 100,
    burst: 200,
    enabled: true,
    expires_at: null,
    last_used_at: null,
    created_at: "2026-08-01T00:00:00Z",
    updated_at: "2026-08-01T00:00:00Z",
    revoked_at: null,
    ...overrides,
  };
}

function mountPage() {
  return mount(TokensPage, {
    global: {
      stubs: {
        Teleport: true,
        ElDialog: {
          template: '<div><slot name="header" /><slot /></div>',
        },
      },
    },
  });
}

describe("TokensPage", () => {
  afterEach(() => {
    vi.clearAllMocks();
    vi.unstubAllGlobals();
  });

  it("shows token status and switches to the API guide", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        if (String(input).endsWith("/channels")) return response({ items: [] });
        return response({
          items: [
            token({
              expires_at: "2025-01-01T00:00:00Z",
              last_used_at: "2026-08-01T01:00:00Z",
            }),
          ],
        });
      }),
    );

    const wrapper = mountPage();
    await flushPromises();

    expect(wrapper.text()).toContain("生产环境部署");
    expect(wrapper.text()).toContain("已过期");
    expect(wrapper.text()).toContain("发送消息");

    await wrapper.findAll('[role="tab"]')[1]!.trigger("click");
    expect(wrapper.text()).toContain("/api/v1/messages");
    expect(wrapper.text()).toContain("API Token 认证");
    expect(wrapper.text()).toContain("/api/v1/push");
    await wrapper
      .findAll("button")
      .find((button) => button.text().includes("发起调用"))!
      .trigger("click");
    expect(wrapper.text()).toContain("API 调试");
    expect(wrapper.text()).toContain("请求内容");
    expect(wrapper.text()).toContain("响应内容");
  });

  it("submits only writable fields when editing", async () => {
    let updateBody: Record<string, unknown> | undefined;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        if (String(input).endsWith("/channels")) return response({ items: [] });
        if (init?.method === "PUT") {
          updateBody = JSON.parse(String(init.body)) as Record<string, unknown>;
          return response({ updated: true });
        }
        return response({ items: [token()] });
      }),
    );

    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[aria-label="编辑 生产环境部署"]').trigger("click");
    await wrapper
      .get('input[placeholder="例如：生产环境部署通知"]')
      .setValue("部署机器人");
    await wrapper.get("form.token-form").trigger("submit");
    await flushPromises();

    expect(updateBody?.name).toBe("部署机器人");
    expect(updateBody?.scopes).toEqual(["messages:send", "messages:read:self"]);
    expect(updateBody).not.toHaveProperty("id");
    expect(updateBody).not.toHaveProperty("prefix");
    expect(updateBody).not.toHaveProperty("last_used_at");
  });

  it("maintains scope dependencies and reveals a created token once", async () => {
    let createBody: Record<string, unknown> | undefined;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        if (String(input).endsWith("/channels")) return response({ items: [] });
        if (init?.method === "POST") {
          createBody = JSON.parse(String(init.body)) as Record<string, unknown>;
          return response({ ...token(), token: "nr_live_secret" });
        }
        return response({ items: [] });
      }),
    );

    const wrapper = mountPage();
    await flushPromises();
    await wrapper
      .findAll("button")
      .find((button) => button.text().includes("创建令牌"))!
      .trigger("click");
    await wrapper
      .get('input[placeholder="例如：生产环境部署通知"]')
      .setValue("CI 发布");

    const combined = wrapper
      .findAll(".scope-option")
      .find((option) => option.text().includes("直接投递并应用路由"))!;
    await combined.get('input[type="checkbox"]').setValue(true);

    const send = wrapper
      .findAll(".scope-option")
      .find((option) => option.text().includes("messages:send"))!;
    await send.get('input[type="checkbox"]').setValue(false);

    await wrapper.get("form.token-form").trigger("submit");
    await flushPromises();

    expect(createBody?.scopes).toEqual(["messages:read:self"]);
    expect(wrapper.text()).toContain("API 令牌仅显示一次");
    expect(wrapper.text()).toContain("nr_live_secret");
  });

  it("copies the selected cURL example", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", { clipboard: { writeText } });
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => response({ items: [] })),
    );

    const wrapper = mountPage();
    await flushPromises();
    await wrapper.findAll('[role="tab"]')[1]!.trigger("click");
    await wrapper.get('[aria-label="复制请求"]').trigger("click");

    expect(writeText).toHaveBeenCalledOnce();
    expect(writeText.mock.calls[0]![0]).toContain("/api/v1/push");
  });

  it("does not revoke a token when confirmation is cancelled", async () => {
    let revokeRequests = 0;
    confirmAction.mockResolvedValue(false);
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        if (String(input).endsWith("/channels")) return response({ items: [] });
        if (init?.method === "DELETE") revokeRequests += 1;
        return response({ items: [token()] });
      }),
    );

    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[aria-label="撤销 生产环境部署"]').trigger("click");
    await flushPromises();

    expect(confirmAction).toHaveBeenCalledOnce();
    expect(revokeRequests).toBe(0);
  });

  it("blocks deletion with a hint when a revoked token is within 24 hours", async () => {
    let deleteRequests = 0;
    const recentRevoked = new Date(
      Date.now() - 2 * 60 * 60 * 1000,
    ).toISOString();
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        if (String(input).endsWith("/channels")) return response({ items: [] });
        if (init?.method === "DELETE") deleteRequests += 1;
        return response({
          items: [token({ enabled: false, revoked_at: recentRevoked })],
        });
      }),
    );

    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[aria-label="删除 生产环境部署"]').trigger("click");
    await flushPromises();

    expect(confirmAction).not.toHaveBeenCalled();
    expect(deleteRequests).toBe(0);
    expect(wrapper.text()).toContain("需在撤销满 24 小时后才能删除");
  });

  it("deletes a revoked token after 24 hours when confirmed", async () => {
    let deleteRequests = 0;
    confirmAction.mockResolvedValue(true);
    const oldRevoked = new Date(Date.now() - 25 * 60 * 60 * 1000).toISOString();
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        if (String(input).endsWith("/channels")) return response({ items: [] });
        if (init?.method === "DELETE") {
          deleteRequests += 1;
          return response({ deleted: true });
        }
        return response({
          items:
            deleteRequests > 0
              ? []
              : [token({ enabled: false, revoked_at: oldRevoked })],
        });
      }),
    );

    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[aria-label="删除 生产环境部署"]').trigger("click");
    await flushPromises();

    expect(confirmAction).toHaveBeenCalledOnce();
    expect(deleteRequests).toBe(1);
    expect(wrapper.text()).toContain("已删除“生产环境部署”");
  });
});
