import { mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";

import LoginPage from "./LoginPage.vue";
import SetupPage from "./SetupPage.vue";

describe("authentication forms", () => {
  afterEach(() => {
    delete window.turnstile;
    vi.restoreAllMocks();
  });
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

  it("requires a Turnstile token and resets it after login failure", async () => {
    let callback: ((token: string) => void) | undefined;
    const reset = vi.fn();
    window.turnstile = {
      render: vi.fn((_element, options) => {
        callback = options.callback as (token: string) => void;
        return "widget";
      }),
      reset,
      remove: vi.fn(),
    };
    const wrapper = mount(LoginPage, {
      props: {
        busy: false,
        error: "",
        turnstileEnabled: true,
        turnstileSiteKey: "site-key",
      },
    });
    await vi.waitFor(() => expect(window.turnstile?.render).toHaveBeenCalled());
    expect(
      wrapper.get('button[type="submit"]').attributes("disabled"),
    ).toBeDefined();
    callback?.("challenge-token");
    await wrapper.vm.$nextTick();
    expect(
      wrapper.get('button[type="submit"]').attributes("disabled"),
    ).toBeUndefined();
    await wrapper.get('input[name="username"]').setValue("admin");
    await wrapper
      .get('input[name="password"]')
      .setValue("password long enough");
    await wrapper.get("form").trigger("submit");
    expect(wrapper.emitted("submit")?.[0]).toEqual([
      "admin",
      "password long enough",
      "challenge-token",
    ]);
    await wrapper.setProps({ error: "登录失败" });
    expect(reset).toHaveBeenCalledWith("widget");
    expect(
      wrapper.get('button[type="submit"]').attributes("disabled"),
    ).toBeDefined();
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
