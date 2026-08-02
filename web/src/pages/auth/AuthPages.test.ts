import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";

import LoginPage from "./LoginPage.vue";
import SetupPage from "./SetupPage.vue";

describe("authentication forms", () => {
  it("associates a login submission error with the busy form", () => {
    const wrapper = mount(LoginPage, {
      props: { busy: true, error: "登录失败" },
    });

    expect(wrapper.get("form").attributes()).toMatchObject({
      "aria-busy": "true",
      "aria-describedby": "login-submit-error",
    });
    expect(wrapper.get("#login-submit-error").attributes("role")).toBe("alert");
  });

  it("associates setup errors and password mismatch feedback", async () => {
    const wrapper = mount(SetupPage, {
      props: { busy: false, error: "初始化失败", requiresToken: false },
    });

    expect(wrapper.get("form").attributes()).toMatchObject({
      "aria-busy": "false",
      "aria-describedby": "setup-submit-error",
    });
    expect(wrapper.get("#setup-submit-error").attributes("role")).toBe("alert");

    await wrapper.get('input[name="password"]').setValue("123456789012");
    const confirmation = wrapper.get('input[name="confirmation"]');
    await confirmation.setValue("123456789013");

    expect(confirmation.attributes()).toMatchObject({
      "aria-invalid": "true",
      "aria-describedby": "setup-password-mismatch",
    });
    expect(wrapper.get("#setup-password-mismatch").text()).toBe(
      "两次输入的密码不一致",
    );

    await confirmation.setValue("123456789012");
    expect(confirmation.attributes("aria-invalid")).toBeUndefined();
    expect(confirmation.attributes("aria-describedby")).toBeUndefined();
    expect(wrapper.find("#setup-password-mismatch").exists()).toBe(false);
  });
});
