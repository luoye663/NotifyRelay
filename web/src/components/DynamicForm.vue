<script setup lang="ts">
import { reactive, useId, watch } from "vue";
import KeyValueEditor from "./KeyValueEditor.vue";
import SecretInput from "./SecretInput.vue";
import type { FormField, FormSchema } from "../providers/types";

const props = withDefaults(
  defineProps<{
    schema: FormSchema;
    modelValue: Record<string, unknown>;
    errors?: Record<string, string>;
    setSecrets?: Record<string, boolean>;
    clearSecretKeys?: string[];
  }>(),
  {
    errors: () => ({}),
    setSecrets: () => ({}),
    clearSecretKeys: () => [],
  },
);
const emit = defineEmits<{
  "update:modelValue": [value: Record<string, unknown>];
  "toggle-secret-clear": [key: string, clear: boolean];
}>();
const localErrors = reactive<Record<string, string>>({});
const formId = useId();

watch(
  () => props.schema,
  (schema) => {
    const next = { ...props.modelValue };
    for (const section of schema.sections) {
      for (const field of section.fields) {
        if (!(field.key in next) && field.default !== undefined) {
          next[field.key] = JSON.parse(
            JSON.stringify(field.default),
          ) as unknown;
        }
      }
    }
    emit("update:modelValue", next);
  },
  { immediate: true },
);

function setValue(key: string, value: unknown) {
  delete localErrors[key];
  emit("update:modelValue", { ...props.modelValue, [key]: value });
}
function inputValue(event: unknown) {
  return (event as { target: { value: string } }).target.value;
}
function stringList(event: unknown) {
  return inputValue(event)
    .split(",")
    .map((item) => item.trim())
    .filter(Boolean);
}
function multiSelect(event: unknown) {
  const options = (
    event as {
      target: { selectedOptions: ArrayLike<{ value: string }> };
    }
  ).target.selectedOptions;
  return Array.from(options).map((option) => option.value);
}
function checked(event: unknown) {
  return (event as { target: { checked: boolean } }).target.checked;
}
function stringValues(key: string) {
  const value = props.modelValue[key];
  return Array.isArray(value) ? value.map(String) : [];
}
function keyValues(key: string) {
  const value = props.modelValue[key];
  return value && typeof value === "object"
    ? (value as Record<string, string>)
    : {};
}
function visible(field: FormField) {
  const rule = field.visible_when;
  if (!rule) return true;
  const actual = props.modelValue[rule.field];
  if (rule.op === "equals") return actual === rule.value;
  if (rule.op === "not_equals") return actual !== rule.value;
  return Array.isArray(rule.value) && rule.value.includes(actual);
}
function fieldError(field: FormField) {
  return props.errors[field.key] || localErrors[field.key] || "";
}
function fieldId(sectionKey: string, fieldKey: string) {
  return `${formId}-${sectionKey}-${fieldKey}`;
}
function fieldLabelId(sectionKey: string, fieldKey: string) {
  return `${fieldId(sectionKey, fieldKey)}-label`;
}
function fieldDescribedBy(sectionKey: string, field: FormField) {
  const id = fieldId(sectionKey, field.key);
  return (
    [field.help && `${id}-help`, fieldError(field) && `${id}-error`]
      .filter(Boolean)
      .join(" ") || undefined
  );
}
function fieldAttrs(sectionKey: string, field: FormField) {
  return {
    id: fieldId(sectionKey, field.key),
    "aria-invalid": Boolean(fieldError(field)),
    "aria-describedby": fieldDescribedBy(sectionKey, field),
  };
}
function isWideField(field: FormField) {
  return ["textarea", "template", "json", "key_value", "multi_select"].includes(
    field.type,
  );
}
function validate() {
  for (const key of Object.keys(localErrors)) delete localErrors[key];
  for (const section of props.schema.sections) {
    for (const field of section.fields) {
      if (!visible(field)) continue;
      const value = props.modelValue[field.key];
      const empty = value === undefined || value === null || value === "";
      const keptSecret =
        field.secret &&
        props.setSecrets[field.key] &&
        !props.clearSecretKeys.includes(field.key);
      if (field.required && empty && !keptSecret) {
        localErrors[field.key] = "此字段为必填项";
        continue;
      }
      if (empty) continue;
      if (field.type === "json") {
        try {
          JSON.parse(String(value));
        } catch {
          localErrors[field.key] = "JSON 不合法";
        }
      }
      if (field.type === "url") {
        try {
          const parsed = new globalThis.URL(String(value));
          if (
            field.validation?.allowed_schemes?.length &&
            !field.validation.allowed_schemes.includes(
              parsed.protocol.slice(0, -1),
            )
          ) {
            localErrors[field.key] = "URL 协议不受支持";
          }
        } catch {
          localErrors[field.key] = "URL 不合法";
        }
      }
      if (field.type === "number") {
        const number = Number(value);
        if (
          field.validation?.min !== undefined &&
          number < field.validation.min
        )
          localErrors[field.key] = `不能小于 ${field.validation.min}`;
        if (
          field.validation?.max !== undefined &&
          number > field.validation.max
        )
          localErrors[field.key] = `不能大于 ${field.validation.max}`;
      }
    }
  }
  return Object.keys(localErrors).length === 0;
}

defineExpose({ validate });
</script>

<template>
  <div class="dynamic-form">
    <section
      v-for="section in schema.sections"
      :key="section.key"
      class="form-section"
    >
      <header>
        <h2>{{ section.title }}</h2>
        <p v-if="section.description">{{ section.description }}</p>
      </header>
      <div class="field-grid">
        <label
          v-for="field in section.fields"
          v-show="visible(field)"
          :key="field.key"
          :for="fieldId(section.key, field.key)"
          :class="[
            'dynamic-field',
            {
              advanced: field.advanced,
              'dynamic-field-wide': isWideField(field),
            },
          ]"
        >
          <span :id="fieldLabelId(section.key, field.key)"
            >{{ field.label }}
            <b v-if="field.required" aria-hidden="true">*</b></span
          >
          <SecretInput
            v-if="field.secret && field.type !== 'key_value'"
            v-bind="fieldAttrs(section.key, field)"
            :model-value="String(modelValue[field.key] ?? '')"
            :placeholder="field.placeholder"
            @update:model-value="setValue(field.key, $event)"
          />
          <input
            v-else-if="['text', 'url', 'email'].includes(field.type)"
            v-bind="fieldAttrs(section.key, field)"
            :type="field.type === 'text' ? 'text' : field.type"
            :value="String(modelValue[field.key] ?? '')"
            :placeholder="field.placeholder"
            :required="field.required"
            :minlength="field.validation?.min_length"
            :maxlength="field.validation?.max_length"
            @input="setValue(field.key, inputValue($event))"
          />
          <input
            v-else-if="field.type === 'number'"
            v-bind="fieldAttrs(section.key, field)"
            type="number"
            :value="modelValue[field.key]"
            :min="field.validation?.min"
            :max="field.validation?.max"
            @input="setValue(field.key, Number(inputValue($event)))"
          />
          <span v-else-if="field.type === 'switch'" class="switch-control">
            <input
              v-bind="fieldAttrs(section.key, field)"
              type="checkbox"
              :aria-label="field.label"
              :checked="Boolean(modelValue[field.key])"
              @change="setValue(field.key, checked($event))"
            />
            <span aria-hidden="true"></span>
          </span>
          <select
            v-else-if="field.type === 'select'"
            v-bind="fieldAttrs(section.key, field)"
            :value="modelValue[field.key]"
            @change="setValue(field.key, inputValue($event))"
          >
            <option
              v-for="option in field.options"
              :key="String(option.value)"
              :value="String(option.value)"
            >
              {{ option.label }}
            </option>
          </select>
          <select
            v-else-if="field.type === 'multi_select'"
            v-bind="fieldAttrs(section.key, field)"
            multiple
            :value="stringValues(field.key)"
            @change="setValue(field.key, multiSelect($event))"
          >
            <option
              v-for="option in field.options"
              :key="String(option.value)"
              :value="String(option.value)"
            >
              {{ option.label }}
            </option>
          </select>
          <textarea
            v-else-if="['textarea', 'template', 'json'].includes(field.type)"
            v-bind="fieldAttrs(section.key, field)"
            :value="String(modelValue[field.key] ?? '')"
            :placeholder="field.placeholder"
            :class="{
              'code-input': field.type === 'json' || field.type === 'template',
            }"
            @input="setValue(field.key, inputValue($event))"
            @blur="field.type === 'json' && validate()"
          ></textarea>
          <input
            v-else-if="field.type === 'tags' || field.type === 'email_list'"
            v-bind="fieldAttrs(section.key, field)"
            type="text"
            :value="stringValues(field.key).join(', ')"
            :placeholder="field.placeholder ?? '使用逗号分隔'"
            @input="setValue(field.key, stringList($event))"
          />
          <KeyValueEditor
            v-else-if="field.type === 'key_value'"
            v-bind="fieldAttrs(section.key, field)"
            :aria-labelledby="fieldLabelId(section.key, field.key)"
            :model-value="keyValues(field.key)"
            @update:model-value="setValue(field.key, $event)"
          />
          <span
            v-if="field.secret && setSecrets[field.key]"
            class="secret-state"
          >
            <small>{{
              clearSecretKeys.includes(field.key)
                ? "保存后清除"
                : "已安全保存，留空保持不变"
            }}</small>
            <label class="clear-secret">
              <input
                type="checkbox"
                :checked="clearSecretKeys.includes(field.key)"
                @change="
                  emit('toggle-secret-clear', field.key, checked($event))
                "
              />
              清除
            </label>
          </span>
          <small
            v-if="field.help"
            :id="`${fieldId(section.key, field.key)}-help`"
            >{{ field.help }}</small
          >
          <small
            v-if="fieldError(field)"
            :id="`${fieldId(section.key, field.key)}-error`"
            class="field-error"
            role="alert"
            >{{ fieldError(field) }}</small
          >
        </label>
      </div>
    </section>
  </div>
</template>
