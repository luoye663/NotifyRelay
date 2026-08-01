import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import TemplatesPage from "./TemplatesPage.vue";

describe("TemplatesPage", () => {
  afterEach(() => vi.unstubAllGlobals());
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
      version: 1,
      enabled: true,
      is_builtin: true,
      reference_count: 0,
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
      if (path.endsWith("/clone"))
        return { ok: true, json: async () => ({ data: clone }) };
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
    const wrapper = mount(TemplatesPage);
    await flushPromises();
    expect(wrapper.text()).toContain("Generic JSON");
    await wrapper.get(".template-row button.secondary").trigger("click");
    await flushPromises();
    expect(wrapper.get("h1").text()).toBe("编辑模板");
    await wrapper.get(".preview-pane button").trigger("click");
    await flushPromises();
    expect(wrapper.get(".payload-preview").text()).toContain(
      "Database latency high",
    );
    expect(wrapper.html()).not.toContain("v-html");
  });
});
