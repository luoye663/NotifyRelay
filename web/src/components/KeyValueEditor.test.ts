import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";

import KeyValueEditor from "./KeyValueEditor.vue";

describe("KeyValueEditor", () => {
  it("includes row numbers in control labels", async () => {
    const wrapper = mount(KeyValueEditor, {
      props: { modelValue: { First: "one", Second: "two" } },
    });

    expect(
      wrapper.get('[aria-label="第 1 行键"]').attributes("aria-label"),
    ).toBe("第 1 行键");
    expect(
      wrapper.get('[aria-label="第 1 行值"]').attributes("aria-label"),
    ).toBe("第 1 行值");
    expect(
      wrapper.get('[aria-label="删除第 2 行键值对"]').attributes("aria-label"),
    ).toBe("删除第 2 行键值对");
  });

  it("reports duplicate keys without emitting an overwritten value", async () => {
    const wrapper = mount(KeyValueEditor, {
      props: {
        modelValue: { First: "one", Second: "two" },
      },
      attrs: {
        id: "headers",
        "aria-describedby": "headers-help",
      },
    });
    const keyInputs = wrapper.findAll('input[placeholder="Header-Name"]');
    await keyInputs[1].setValue("First");

    expect(wrapper.emitted("update:modelValue")).toBeUndefined();
    expect(wrapper.get('[role="alert"]').text()).toContain("First");
    expect(keyInputs[0].attributes("aria-invalid")).toBe("true");
    expect(keyInputs[1].attributes("aria-describedby")).toBe(
      "headers-help headers-duplicate-error",
    );

    await keyInputs[1].setValue("Third");
    expect(wrapper.emitted("update:modelValue")?.at(-1)?.[0]).toEqual({
      First: "one",
      Third: "two",
    });
    expect(wrapper.find('[role="alert"]').exists()).toBe(false);
  });
});
