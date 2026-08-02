import { mount } from "@vue/test-utils";
import { defineComponent, ref } from "vue";
import { describe, expect, it } from "vitest";

import DynamicForm from "./DynamicForm.vue";
import type { FormSchema } from "../providers/types";

const telegramSchema: FormSchema = {
  version: 1,
  sections: [
    {
      key: "connection",
      title: "连接",
      fields: [
        {
          key: "bot_token",
          label: "Bot Token",
          type: "secret",
          required: true,
          secret: true,
          write_only: true,
        },
        {
          key: "chat_id",
          label: "Chat ID",
          type: "text",
          required: true,
          secret: false,
          write_only: false,
        },
        {
          key: "message_thread_id",
          label: "话题 ID",
          type: "number",
          required: false,
          secret: false,
          write_only: false,
        },
      ],
    },
    {
      key: "message",
      title: "消息",
      fields: [
        {
          key: "parse_mode",
          label: "解析模式",
          type: "select",
          required: false,
          secret: false,
          write_only: false,
          default: "HTML",
          options: [
            { label: "HTML", value: "HTML" },
            { label: "纯文本", value: "" },
          ],
        },
        {
          key: "disable_notification",
          label: "静默通知",
          type: "switch",
          required: false,
          secret: false,
          write_only: false,
          default: false,
        },
      ],
    },
  ],
};

function host(schema: FormSchema, errors: Record<string, string> = {}) {
  return mount(
    defineComponent({
      components: { DynamicForm },
      setup() {
        const value = ref<Record<string, unknown>>({});
        return { value, schema, errors };
      },
      template:
        '<DynamicForm ref="form" v-model="value" :schema="schema" :errors="errors" />',
    }),
  );
}

describe("DynamicForm", () => {
  it("renders the Telegram schema and applies defaults", async () => {
    const wrapper = host(telegramSchema);
    await wrapper.vm.$nextTick();
    expect(wrapper.text()).toContain("Bot Token");
    expect(wrapper.text()).toContain("Chat ID");
    expect(wrapper.find('input[type="password"]').exists()).toBe(true);
    expect(wrapper.find('input[type="number"]').exists()).toBe(true);
    expect(wrapper.find('input[type="checkbox"]').exists()).toBe(true);
    expect(wrapper.find("select").element.value).toBe("HTML");
  });

  it("renders every controlled field family", () => {
    const types = [
      "text",
      "url",
      "email",
      "email_list",
      "number",
      "switch",
      "select",
      "multi_select",
      "textarea",
      "tags",
      "key_value",
      "json",
      "template",
    ] as const;
    const schema: FormSchema = {
      version: 1,
      sections: [
        {
          key: "all",
          title: "All",
          fields: types.map((type) => ({
            key: type,
            label: type,
            type,
            required: false,
            secret: false,
            write_only: false,
            options: type.includes("select")
              ? [{ label: "One", value: "one" }]
              : undefined,
          })),
        },
      ],
    };
    const wrapper = host(schema);
    expect(wrapper.find('input[type="url"]').exists()).toBe(true);
    expect(wrapper.find('input[type="email"]').exists()).toBe(true);
    expect(wrapper.find("select[multiple]").exists()).toBe(true);
    expect(wrapper.findAll("textarea")).toHaveLength(3);
    expect(wrapper.find(".key-value-editor").exists()).toBe(true);
    expect(wrapper.findAll(".dynamic-field-wide")).toHaveLength(5);
  });

  it("does not duplicate secret fields with a specialized input type", () => {
    const schema: FormSchema = {
      version: 1,
      sections: [
        {
          key: "request",
          title: "Request",
          fields: [
            {
              key: "webhook_url",
              label: "Webhook URL",
              type: "url",
              required: true,
              secret: true,
              write_only: true,
            },
          ],
        },
      ],
    };
    const wrapper = host(schema);
    expect(wrapper.findAll("input")).toHaveLength(1);
    expect(wrapper.find('input[type="password"]').exists()).toBe(true);
    expect(wrapper.find('input[type="url"]').exists()).toBe(false);
  });

  it("handles conditional visibility and maps external errors", async () => {
    const schema: FormSchema = {
      version: 1,
      sections: [
        {
          key: "auth",
          title: "Auth",
          fields: [
            {
              key: "auth_type",
              label: "认证",
              type: "select",
              required: true,
              secret: false,
              write_only: false,
              default: "none",
              options: [
                { label: "无", value: "none" },
                { label: "Bearer", value: "bearer" },
              ],
            },
            {
              key: "token",
              label: "Token",
              type: "secret",
              required: true,
              secret: true,
              write_only: true,
              visible_when: {
                field: "auth_type",
                op: "equals",
                value: "bearer",
              },
            },
          ],
        },
      ],
    };
    const wrapper = host(schema, { auth_type: "后端错误" });
    await wrapper.vm.$nextTick();
    expect(wrapper.get('[role="alert"]').text()).toBe("后端错误");
    const tokenField = wrapper.findAll(".dynamic-field")[1];
    expect((tokenField.element as HTMLElement).style.display).toBe("none");
    await wrapper.get("select").setValue("bearer");
    expect((tokenField.element as HTMLElement).style.display).not.toBe("none");
  });

  it("associates labels, help, and errors with every field control", async () => {
    const schema: FormSchema = {
      version: 1,
      sections: [
        {
          key: "settings",
          title: "Settings",
          fields: [
            {
              key: "endpoint",
              label: "Endpoint",
              type: "url",
              required: true,
              secret: false,
              write_only: false,
              help: "HTTPS only",
            },
            {
              key: "enabled",
              label: "Enabled",
              type: "switch",
              required: false,
              secret: false,
              write_only: false,
            },
          ],
        },
      ],
    };
    const wrapper = host(schema, { endpoint: "Invalid endpoint" });
    await wrapper.vm.$nextTick();

    const endpoint = wrapper.get('input[type="url"]');
    const endpointId = endpoint.attributes("id");
    expect(endpointId).toBeTruthy();
    expect(wrapper.get(`label[for="${endpointId}"]`).text()).toContain(
      "Endpoint",
    );
    expect(endpoint.attributes("aria-invalid")).toBe("true");
    const describedBy = endpoint.attributes("aria-describedby");
    expect(describedBy).toBeTruthy();
    const descriptions = describedBy!.split(" ");
    expect(descriptions).toEqual([`${endpointId}-help`, `${endpointId}-error`]);
    expect(wrapper.get(`#${descriptions[0]}`).text()).toBe("HTTPS only");
    expect(wrapper.get(`#${descriptions[1]}`).text()).toBe("Invalid endpoint");

    const toggle = wrapper.get('input[type="checkbox"]');
    expect(toggle.attributes("id")).toBeTruthy();
    expect(toggle.attributes("aria-label")).toBe("Enabled");
    expect(toggle.attributes("aria-invalid")).toBe("false");
  });

  it("validates required and JSON fields", async () => {
    const schema: FormSchema = {
      version: 1,
      sections: [
        {
          key: "payload",
          title: "Payload",
          fields: [
            {
              key: "name",
              label: "名称",
              type: "text",
              required: true,
              secret: false,
              write_only: false,
            },
            {
              key: "body",
              label: "JSON",
              type: "json",
              required: true,
              secret: false,
              write_only: false,
            },
          ],
        },
      ],
    };
    const wrapper = host(schema);
    await wrapper.vm.$nextTick();
    const form = wrapper.getComponent(DynamicForm);
    expect((form.vm as unknown as { validate(): boolean }).validate()).toBe(
      false,
    );
    await wrapper.get('input[type="text"]').setValue("channel");
    await wrapper.get("textarea").setValue("{bad json}");
    expect((form.vm as unknown as { validate(): boolean }).validate()).toBe(
      false,
    );
    await wrapper.vm.$nextTick();
    expect(wrapper.text()).toContain("JSON 不合法");
    await wrapper.get("textarea").setValue('{"ok":true}');
    expect((form.vm as unknown as { validate(): boolean }).validate()).toBe(
      true,
    );
  });

  it("keeps an existing secret without placing it in the input", async () => {
    const wrapper = mount(DynamicForm, {
      props: {
        schema: telegramSchema,
        modelValue: { chat_id: "chat-1" },
        setSecrets: { bot_token: true },
        clearSecretKeys: [],
        "onUpdate:modelValue": () => undefined,
      },
    });
    await wrapper.vm.$nextTick();
    expect(
      (wrapper.get('input[type="password"]').element as HTMLInputElement).value,
    ).toBe("");
    expect(wrapper.text()).toContain("已安全保存，留空保持不变");
    expect(wrapper.vm.validate()).toBe(true);
    await wrapper.setProps({ clearSecretKeys: ["bot_token"] });
    expect(wrapper.vm.validate()).toBe(false);
  });
});
