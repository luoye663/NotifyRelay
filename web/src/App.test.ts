import { flushPromises, mount } from "@vue/test-utils";
import { createPinia } from "pinia";
import { afterEach, describe, expect, it, vi } from "vitest";

import App from "./App.vue";

describe("App", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("renders first-run setup without persisting credentials", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue({
        ok: true,
        json: async () => ({
          data: { available: true, requires_token: false },
          request_id: "test",
        }),
      }),
    );
    const wrapper = mount(App, { global: { plugins: [createPinia()] } });
    await flushPromises();

    expect(wrapper.get("h1").text()).toBe("初始化 NotifyRelay");
    expect(localStorage.length).toBe(0);
  });
});
