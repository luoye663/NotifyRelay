import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";

import SecretInput from "./SecretInput.vue";

describe("SecretInput", () => {
  it("forwards id and ARIA attributes to its input", () => {
    const wrapper = mount(SecretInput, {
      attrs: {
        id: "api-token",
        "aria-invalid": "true",
        "aria-describedby": "api-token-error",
        class: "consumer-class",
      },
    });

    const input = wrapper.get("input");
    expect(input.attributes("id")).toBe("api-token");
    expect(input.attributes("aria-invalid")).toBe("true");
    expect(input.attributes("aria-describedby")).toBe("api-token-error");
    expect(wrapper.classes()).toContain("consumer-class");
  });
});
