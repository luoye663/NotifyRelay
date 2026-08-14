import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";

import LifecycleBadge from "./LifecycleBadge.vue";

const states = [
  ["enabled", "已启用"],
  ["disabled", "已停用"],
  ["archived", "已归档"],
  ["expired", "已过期"],
  ["revoked", "已撤销"],
] as const;

describe("LifecycleBadge", () => {
  it.each(states)(
    "renders the %s state with an icon and label",
    (state, label) => {
      const wrapper = mount(LifecycleBadge, { props: { state, label } });

      expect(wrapper.classes()).toContain(`is-${state}`);
      expect(wrapper.text()).toBe(label);
      expect(wrapper.get("svg").attributes("aria-hidden")).toBe("true");
    },
  );
});
