import { mount } from "@vue/test-utils";
import { createPinia } from "pinia";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";

import AdminLayout from "./AdminLayout.vue";

describe("AdminLayout", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("collapses the desktop navigation into an icon rail", async () => {
    vi.stubGlobal("matchMedia", () => ({
      matches: true,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }));
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: "/", component: { template: "<p>页面内容</p>" } },
        { path: "/:pathMatch(.*)*", component: { template: "<p></p>" } },
      ],
    });
    await router.push("/");
    await router.isReady();
    const wrapper = mount(AdminLayout, {
      global: { plugins: [createPinia(), router] },
    });

    expect(wrapper.find(".admin-sidebar").exists()).toBe(true);
    wrapper.get('[aria-label="收起导航"]');

    await wrapper.get('[aria-label="收起导航"]').trigger("click");
    expect(wrapper.find(".admin-sidebar").exists()).toBe(true);
    expect(wrapper.classes()).toContain("sidebar-collapsed");
    wrapper.get('[aria-label="展开导航"]');
    expect(wrapper.text()).toContain("页面内容");

    await wrapper.get('[aria-label="展开导航"]').trigger("click");
    expect(wrapper.find(".admin-sidebar").exists()).toBe(true);
    expect(wrapper.classes()).not.toContain("sidebar-collapsed");
    expect(wrapper.text()).toContain("页面内容");
  });
});
