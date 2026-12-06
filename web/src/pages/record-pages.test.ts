import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Component } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";

import { managementAPI } from "../api/management";
import { deliveryAPI } from "../deliveries/api";
import { digestAPI } from "../digests/api";
import AuditPage from "./audit/AuditPage.vue";
import DeliveriesPage from "./deliveries/DeliveriesPage.vue";
import DigestsPage from "./digests/DigestsPage.vue";
import MessagesPage from "./messages/MessagesPage.vue";

vi.mock("../api/events", () => ({ useEventInvalidation: vi.fn() }));
vi.mock("../api/management", () => ({
  managementAPI: {
    audit: vi.fn(),
    message: vi.fn(),
    messages: vi.fn(),
  },
}));
vi.mock("../deliveries/api", () => ({
  deliveryAPI: { get: vi.fn(), list: vi.fn() },
}));
vi.mock("../digests/api", () => ({
  digestAPI: { get: vi.fn(), list: vi.fn() },
}));

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

async function mountPage(path: string, component: Component) {
  const routePath = path.split("?")[0];
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: routePath, component }],
  });
  await router.push(path);
  await router.isReady();
  return {
    router,
    wrapper: mount(component, {
      props: path.startsWith("/dead-letters") ? { initialMode: "dead" } : {},
      global: { plugins: [router] },
    }),
  };
}

describe("record pages", () => {
  afterEach(() => {
    vi.clearAllMocks();
  });

  it.each([
    ["delivery", "/deliveries", DeliveriesPage, deliveryAPI.list],
    ["digest", "/digests", DigestsPage, digestAPI.list],
  ] as const)(
    "shows initial %s loading without an empty state",
    async (_, path, page, list) => {
      const request = deferred<{ items: never[] }>();
      vi.mocked(list).mockReturnValue(request.promise);

      const { wrapper } = await mountPage(path, page);

      expect(wrapper.get('[role="table"]').attributes("aria-busy")).toBe(
        "true",
      );
      expect(wrapper.text()).toContain("正在加载");
      expect(wrapper.text()).not.toContain(
        path === "/digests" ? "暂无摘要桶" : "暂无投递任务",
      );

      request.resolve({ items: [] });
      await flushPromises();
      expect(wrapper.get('[role="table"]').attributes("aria-busy")).toBe(
        "false",
      );
      expect(wrapper.text()).toContain(
        path === "/digests" ? "暂无摘要桶" : "暂无投递任务",
      );
      wrapper.unmount();
    },
  );

  it.each(["/deliveries", "/dead-letters"])(
    "opens delivery details from the row on %s",
    async (path) => {
      const item = {
        id: "delivery-1",
        message_id: "message-1",
        channel_id: "channel-1",
        channel_name: "Ops",
        provider_type: "webhook",
        kind: "immediate",
        status: "succeeded",
        attempt_count: 1,
        max_attempts: 3,
        retry_policy_id: "legacy-v1",
        available_at: "2026-01-01T00:00:00Z",
        created_at: "2026-01-01T00:00:00Z",
        updated_at: "2026-01-01T00:00:00Z",
      };
      vi.mocked(deliveryAPI.list).mockResolvedValue({
        items: [item],
      });
      vi.mocked(deliveryAPI.get).mockResolvedValue({
        ...item,
        attempts: [],
      });
      const { wrapper } = await mountPage(path, DeliveriesPage);
      await flushPromises();

      await wrapper.get(".delivery-row").trigger("click");
      await flushPromises();

      expect(deliveryAPI.get).toHaveBeenCalledWith(
        "delivery-1",
        expect.any(globalThis.AbortSignal),
      );
      expect(wrapper.find(".row-actions button").exists()).toBe(false);
      wrapper.unmount();
    },
  );

  it("shows an 80-character message content preview", async () => {
    const content = `${"内".repeat(80)}尾部`;
    vi.mocked(managementAPI.messages).mockResolvedValue({
      items: [
        {
          id: "message-1",
          request_id: "request-1",
          source: "monitor",
          route_key: "ops",
          title: "CPU 使用率过高",
          content,
          content_format: "text",
          level: "critical",
          status: "routed",
          tags: [],
          metadata: {},
          matched_rules: [],
          created_at: "2026-01-01T00:00:00Z",
          updated_at: "2026-01-01T00:00:00Z",
        },
      ],
    });

    const { wrapper } = await mountPage("/messages", MessagesPage);
    await flushPromises();

    const preview = wrapper.get(".message-content-preview");
    expect(preview.text()).toBe(`${"内".repeat(80)}...`);
    expect(preview.attributes("title")).toBe(content);
    wrapper.unmount();
  });

  it("shows delivery result, key time, and message ID columns", async () => {
    vi.mocked(deliveryAPI.list).mockResolvedValue({
      items: [
        {
          id: "delivery-1",
          message_id: "message-1",
          channel_id: "channel-1",
          channel_name: "Ops",
          provider_type: "webhook",
          kind: "immediate",
          status: "dead",
          attempt_count: 3,
          max_attempts: 3,
          retry_policy_id: "default",
          available_at: "2026-01-01T00:00:00Z",
          completed_at: "2026-01-01T00:05:00Z",
          created_at: "2026-01-01T00:00:00Z",
          updated_at: "2026-01-01T00:05:00Z",
          last_http_status: 500,
          last_error_code: "HTTP_500",
          last_error_message: "server error",
        },
      ],
    });

    const { wrapper } = await mountPage("/deliveries", DeliveriesPage);
    await flushPromises();

    expect(wrapper.get(".delivery-result").text()).toContain("HTTP 500");
    expect(wrapper.get(".delivery-result").text()).toContain("HTTP_500");
    expect(wrapper.get(".delivery-time").text()).toContain("完成");
    expect(wrapper.get(".delivery-message-id").text()).toBe("message-1");
    expect(wrapper.findAll('[role="columnheader"]')).toHaveLength(6);
    wrapper.unmount();
  });

  it("updates the digest filter through Vue Router and preserves other query", async () => {
    vi.mocked(digestAPI.list).mockResolvedValue({ items: [] });
    const { router, wrapper } = await mountPage(
      "/digests?digest_status=open&source=ops",
      DigestsPage,
    );
    await flushPromises();

    expect(wrapper.get("select").element.value).toBe("open");
    await wrapper.get("button.secondary").trigger("click");
    await flushPromises();

    expect(router.currentRoute.value.query).toEqual({ source: "ops" });
    expect(digestAPI.list).toHaveBeenLastCalledWith(
      "",
      expect.any(globalThis.AbortSignal),
    );
    wrapper.unmount();
  });

  it.each([
    [
      "message",
      "/messages",
      MessagesPage,
      managementAPI.messages,
      managementAPI.message,
      ".message-record-row",
    ],
    [
      "delivery",
      "/deliveries",
      DeliveriesPage,
      deliveryAPI.list,
      deliveryAPI.get,
      ".delivery-row",
    ],
    [
      "digest",
      "/digests",
      DigestsPage,
      digestAPI.list,
      digestAPI.get,
      ".digest-row",
    ],
  ] as const)(
    "reports a failed %s detail request in place",
    async (_, path, page, list, get, trigger) => {
      vi.mocked(list).mockResolvedValue({
        items: [
          {
            id: "record-1",
            title: "Record",
            level: "info",
            status: "open",
            source: "test",
            created_at: "2026-01-01T00:00:00Z",
            channel_name: "Ops",
            provider_type: "webhook",
            kind: "immediate",
            attempt_count: 0,
            max_attempts: 3,
            aggregation_key: "ops",
            window_start: "2026-01-01T00:00:00Z",
            window_end: "2026-01-01T01:00:00Z",
            item_count: 1,
            stored_count: 1,
            dropped_count: 0,
          },
        ],
      } as never);
      vi.mocked(get).mockRejectedValue(new Error("详情不可用"));
      const { wrapper } = await mountPage(path, page);
      await flushPromises();

      await wrapper.get(trigger).trigger("click");
      await flushPromises();

      expect(wrapper.get('[role="alert"]').text()).toContain("详情不可用");
      wrapper.unmount();
    },
  );

  it.each([
    ["/messages", MessagesPage, managementAPI.messages],
    ["/audit", AuditPage, managementAPI.audit],
  ] as const)("exposes table semantics on %s", async (path, page, list) => {
    vi.mocked(list).mockResolvedValue({ items: [] });
    const { wrapper } = await mountPage(path, page);
    await flushPromises();

    expect(wrapper.get('[role="table"]')).toBeTruthy();
    expect(wrapper.findAll('[role="columnheader"]').length).toBeGreaterThan(0);
    wrapper.unmount();
  });
});
