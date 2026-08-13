import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import TemplatesPage from "./TemplatesPage.vue";

async function mountPage(path = "/templates") {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: "/templates", component: TemplatesPage }],
  });
  await router.push(path);
  await router.isReady();
  return {
    router,
    wrapper: mount(TemplatesPage, { global: { plugins: [router] } }),
  };
}

describe("TemplatesPage", () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });
  it("clones a built-in template and renders a plain-text preview", async () => {
    const builtin = {
      id: "builtin.generic.json",
      name: "Generic JSON",
      provider_type: "generic_webhook",
      format: "json",
      subject_template: "",
      title_template: "",
      body_template: '{"title":{{ json .Title }}}',
      extra_template_fields: {},
      variable_definitions: [],
      version: 1,
      enabled: true,
      is_builtin: true,
      reference_count: 0,
      deletion_reference_count: 0,
      can_delete: false,
      created_at: "2026-08-01T00:00:00Z",
      updated_at: "2026-08-01T00:00:00Z",
      archived_at: null,
    };
    const clone = {
      ...builtin,
      id: "clone-1",
      name: "Generic JSON 副本",
      is_builtin: false,
    };
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input);
      if (path.endsWith("/provider-types"))
        return {
          ok: true,
          json: async () => ({
            data: {
              items: [
                {
                  type: "generic_webhook",
                  display_name: "Generic Webhook",
                  supported_formats: ["json"],
                },
              ],
            },
          }),
        };
      if (path.endsWith("/clone"))
        return { ok: true, json: async () => ({ data: clone }) };
      if (path.endsWith("/analyze"))
        return {
          ok: true,
          json: async () => ({ data: { variables: [] } }),
        };
      if (path.endsWith("/preview"))
        return {
          ok: true,
          json: async () => ({
            data: {
              payload: { title: "Database latency high" },
              character_length: 33,
              byte_length: 33,
              truncated: false,
            },
          }),
        };
      return { ok: true, json: async () => ({ data: { items: [builtin] } }) };
    });
    vi.stubGlobal("fetch", fetchMock);
    const { router, wrapper } = await mountPage();
    await flushPromises();
    expect(wrapper.text()).not.toContain("Generic JSON");
    await wrapper
      .get(".template-source-tabs button:last-child")
      .trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.query.source).toBe("builtin");
    expect(wrapper.text()).toContain("Generic JSON");
    await wrapper.get('[aria-label="预览模板"]').trigger("click");
    await flushPromises();
    expect(wrapper.get("h1").text()).toBe("预览内置模板");
    expect(
      wrapper.find(".template-form-grid input").attributes("readonly"),
    ).toBe("");
    expect(wrapper.find(".heading-actions button.primary").text()).toContain(
      "克隆并编辑",
    );
    await wrapper.get('[aria-label="刷新预览"]').trigger("click");
    await flushPromises();
    expect(wrapper.get(".payload-preview").text()).toContain(
      "Database latency high",
    );
    expect(wrapper.html()).not.toContain("v-html");
    await wrapper.get(".heading-actions button.primary").trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.query.source).toBe("custom");
    expect(wrapper.get("h1").text()).toBe("编辑模板");
  });

  it("creates a typed preview field for a custom template variable", async () => {
    vi.useFakeTimers();
    let previewMessage: Record<string, unknown> | undefined;
    const fetchMock = vi.fn(
      async (input: RequestInfo | URL, init?: RequestInit) => {
        const path = String(input);
        if (path.endsWith("/provider-types"))
          return {
            ok: true,
            json: async () => ({
              data: {
                items: [
                  {
                    type: "fake",
                    display_name: "测试提供方",
                    supported_formats: ["text"],
                  },
                ],
              },
            }),
          };
        if (path.endsWith("/analyze"))
          return {
            ok: true,
            json: async () => ({ data: { variables: ["Content1"] } }),
          };
        if (path.endsWith("/preview")) {
          previewMessage = (
            JSON.parse(String(init?.body)) as {
              message: Record<string, unknown>;
            }
          ).message;
          return {
            ok: true,
            json: async () => ({
              data: {
                payload: { body: "p95 延迟超过 800ms" },
                character_length: 20,
                byte_length: 28,
                truncated: false,
              },
            }),
          };
        }
        return { ok: true, json: async () => ({ data: { items: [] } }) };
      },
    );
    vi.stubGlobal("fetch", fetchMock);
    const { wrapper } = await mountPage();
    await flushPromises();
    await wrapper.get(".heading-actions .primary").trigger("click");
    await wrapper.get(".template-body").setValue("{{ .Content1 }}");
    await vi.advanceTimersByTimeAsync(300);
    await flushPromises();
    expect(wrapper.get(".variable-name code").text()).toBe(".Content1");
    const customInput = wrapper.get(
      ".custom-sample-fields > label:last-child > input",
    );
    await customInput.setValue("p95 延迟超过 800ms");
    await wrapper.get('[aria-label="刷新预览"]').trigger("click");
    await flushPromises();
    expect((previewMessage?.metadata as Record<string, unknown>).Content1).toBe(
      "p95 延迟超过 800ms",
    );
  });
});
