import { flushPromises, mount } from "@vue/test-utils";
import { createPinia } from "pinia";
import { afterEach, describe, expect, it, vi } from "vitest";

import RoutesPage from "./RoutesPage.vue";

function response(data: unknown) {
  return { ok: true, json: async () => ({ data }) };
}

describe("RoutesPage", () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it("builds a draft visually and previews the unpublished route", async () => {
    vi.useFakeTimers();
    const previewBodies: Array<{
      rule: { match: { all: unknown[] } };
      message: { metadata: unknown };
    }> = [];
    const fetchMock = vi.fn(
      async (input: RequestInfo | URL, init?: RequestInit) => {
        const path = String(input);
        if (path.endsWith("/routes/preview")) {
          previewBodies.push(
            JSON.parse(String(init?.body)) as (typeof previewBodies)[number],
          );
          return response({
            rules: [
              {
                rule_id: "",
                name: "新路由",
                matched: true,
                conditions: [{ field: "route_key", op: "eq", matched: true }],
              },
            ],
            matched_ids: [""],
            targets: null,
          });
        }
        if (path.endsWith("/channels")) {
          return response({
            items: [
              {
                id: "channel-1",
                name: "Ops Webhook",
                provider_type: "generic_webhook",
                enabled: true,
                archived_at: null,
              },
            ],
          });
        }
        if (path.endsWith("/templates")) {
          return response({
            items: [
              {
                id: "template-1",
                name: "Webhook JSON",
                provider_type: "generic_webhook",
                enabled: true,
                archived_at: null,
              },
            ],
          });
        }
        return response({ items: [], revision: 1 });
      },
    );
    vi.stubGlobal("fetch", fetchMock);
    const wrapper = mount(RoutesPage, {
      global: {
        plugins: [createPinia()],
        mocks: { $router: { push: vi.fn() } },
      },
    });
    await flushPromises();

    await wrapper.get("button.primary").trigger("click");
    const steps = wrapper.findAll(".route-step");
    expect(steps.map((step) => step.attributes("data-step"))).toEqual([
      "1",
      "2",
      "3",
    ]);
    expect(steps.map((step) => step.get("h2").text())).toEqual([
      "基本设置",
      "匹配条件",
      "投递目标",
    ]);
    const matchSection = wrapper.get(".match-section");
    expect(matchSection.findAll(".condition-group")).toHaveLength(3);
    expect(wrapper.get(".test-bench-heading h2").text()).toBe("实时验证路由");
    expect(wrapper.text()).not.toContain("路由管理");
    await wrapper.get('[aria-label="添加条件"]').trigger("click");
    await wrapper.find(".condition-row input").setValue("ops");
    await wrapper.get('[aria-label="添加投递目标"]').trigger("click");

    const targetSelects = wrapper.findAll(".target-editor select");
    await targetSelects[0]!.setValue("channel-1");
    await targetSelects[1]!.setValue("template-1");
    await vi.advanceTimersByTimeAsync(350);
    await flushPromises();

    expect(wrapper.text()).toContain("已命中");
    expect(wrapper.text()).toContain("无启用目标");
    expect(wrapper.find(".target-editor").text()).toContain("目标 1");
    await wrapper.get("summary").trigger("click");
    expect(wrapper.find(".route-json").text()).toContain(
      '"channel_id": "channel-1"',
    );
    expect(wrapper.find(".route-json").text()).toContain(
      '"aggregate_max_items": 100',
    );
    expect(wrapper.text()).toContain("三组条件共同判断消息是否命中");
    expect(wrapper.text()).toContain("测试消息元数据");

    expect(previewBodies).not.toHaveLength(0);
    const body = previewBodies[previewBodies.length - 1]!;
    expect(body.rule.match.all).toEqual([
      { field: "route_key", op: "eq", value: "ops" },
    ]);
    expect(body.message.metadata).toEqual({ service: "api" });
  });

  it("renders routes without targets returned by older servers", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input);
      if (path.endsWith("/channels") || path.endsWith("/templates")) {
        return response({ items: [] });
      }
      return response({
        items: [
          {
            id: "route-1",
            name: "Legacy route",
            priority: 10,
            enabled: true,
            stop_on_match: false,
            match: {},
            targets: null,
          },
        ],
        revision: 1,
      });
    });
    vi.stubGlobal("fetch", fetchMock);
    const wrapper = mount(RoutesPage, {
      global: {
        plugins: [createPinia()],
        mocks: { $router: { push: vi.fn() } },
      },
    });
    await flushPromises();

    expect(wrapper.text()).toContain("Legacy route");
    expect(wrapper.text()).toContain("0 个目标");
    expect(wrapper.text()).toContain("匹配所有消息");
  });

  it("summarizes match conditions directly in the route list", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input);
      if (path.endsWith("/channels") || path.endsWith("/templates")) {
        return response({ items: [] });
      }
      return response({
        items: [
          {
            id: "route-1",
            name: "Critical ops",
            priority: 10,
            enabled: true,
            stop_on_match: false,
            match: {
              all: [{ field: "route_key", op: "eq", value: "ops" }],
              any: [{ field: "level", op: "in", value: ["error", "critical"] }],
              none: [
                { field: "source", op: "eq", value: "test" },
                {
                  field: "metadata.service.name",
                  op: "eq",
                  value: "worker",
                },
              ],
            },
            targets: [],
          },
        ],
        revision: 1,
      });
    });
    vi.stubGlobal("fetch", fetchMock);
    const wrapper = mount(RoutesPage, {
      global: {
        plugins: [createPinia()],
        mocks: { $router: { push: vi.fn() } },
      },
    });
    await flushPromises();

    expect(wrapper.text()).toContain("全部满足");
    expect(wrapper.text()).toContain("路由键 等于 ops");
    expect(wrapper.text()).toContain("任一满足");
    expect(wrapper.text()).toContain("级别 属于任一值 error, critical");
    expect(wrapper.text()).toContain("均不满足");
    expect(wrapper.text()).toContain("来源 等于 test");
    expect(wrapper.text()).toContain(
      "元数据字段 metadata.service.name 等于 worker",
    );
  });
});
