import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";

import { router } from "../router";
import NotFoundPage from "./NotFoundPage.vue";

describe("NotFoundPage", () => {
  it("matches unknown paths and links back to the overview", async () => {
    await router.push("/不存在的页面");
    await router.isReady();

    expect(router.currentRoute.value.matched.at(-1)?.path).toBe(
      "/:pathMatch(.*)*",
    );

    const wrapper = mount(NotFoundPage, { global: { plugins: [router] } });
    expect(wrapper.get("h1").text()).toBe("找不到该页面");
    expect(wrapper.get("a").attributes("href")).toBe("/");
    expect(wrapper.get("a").text()).toBe("返回概览");
  });
});
