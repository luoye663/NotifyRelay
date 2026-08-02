import { flushPromises, mount } from "@vue/test-utils";
import { ElDialog } from "element-plus";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Component } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";

import DeliveriesPage from "./deliveries/DeliveriesPage.vue";
import MessagesPage from "./messages/MessagesPage.vue";

function response(data: unknown) {
  return { ok: true, json: async () => ({ data }) };
}

class EventSourceMock {
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;

  addEventListener() {}

  close() {}
}

async function mountPage(path: string, component: Component) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path, component }],
  });
  await router.push(path);
  await router.isReady();
  return mount(component, {
    global: { components: { ElDialog }, plugins: [router] },
  });
}

describe("record detail dialogs", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    document.body.replaceChildren();
  });

  it("opens the message detail in a centered dialog", async () => {
    vi.stubGlobal("EventSource", EventSourceMock);
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const path = String(input);
        if (path.endsWith("/messages/message-1")) {
          return response({
            id: "message-1",
            request_id: "request-1",
            title: "CPU 使用率过高",
            content: "95%",
            status: "routed",
            source: "monitor",
            route_key: "ops",
            deliveries: [],
            digest_targets: [],
          });
        }
        return response({
          items: [
            {
              id: "message-1",
              title: "CPU 使用率过高",
              level: "critical",
              status: "routed",
              source: "monitor",
              created_at: "2026-01-01T00:00:00Z",
            },
          ],
        });
      }),
    );
    const wrapper = await mountPage("/messages", MessagesPage);
    await flushPromises();

    await wrapper.get(".data-row.selectable").trigger("click");
    await flushPromises();

    expect(wrapper.findComponent(ElDialog).props("modelValue")).toBe(true);
    expect(wrapper.text()).toContain("消息详情");
    expect(wrapper.text()).toContain("CPU 使用率过高");
    wrapper.unmount();
  });

  it("opens delivery attempts in a centered dialog", async () => {
    vi.stubGlobal("EventSource", EventSourceMock);
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const path = String(input);
        if (path.endsWith("/deliveries/delivery-1")) {
          return response({
            id: "delivery-1",
            message_id: "message-1",
            channel_id: "channel-1",
            channel_name: "Ops Webhook",
            provider_type: "generic_webhook",
            kind: "immediate",
            status: "dead",
            attempt_count: 1,
            max_attempts: 3,
            last_error_code: "HTTP_500",
            last_error_message: "server error",
            attempts: [],
          });
        }
        return response({
          items: [
            {
              id: "delivery-1",
              message_id: "message-1",
              channel_id: "channel-1",
              channel_name: "Ops Webhook",
              provider_type: "generic_webhook",
              kind: "immediate",
              status: "dead",
              attempt_count: 1,
              max_attempts: 3,
              available_at: "2026-01-01T00:00:00Z",
            },
          ],
        });
      }),
    );
    const wrapper = await mountPage("/deliveries", DeliveriesPage);
    await flushPromises();

    await wrapper.get(".row-actions .secondary").trigger("click");
    await flushPromises();

    expect(wrapper.findComponent(ElDialog).props("modelValue")).toBe(true);
    expect(wrapper.text()).toContain("投递详情");
    expect(wrapper.text()).toContain("HTTP_500");
    wrapper.unmount();
  });
});
