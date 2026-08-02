<script setup lang="ts">
import { computed, ref, useAttrs } from "vue";
import { Eye, EyeOff } from "lucide-vue-next";

defineProps<{ modelValue?: string; placeholder?: string }>();
defineOptions({ inheritAttrs: false });
const emit = defineEmits<{ "update:modelValue": [value: string] }>();
const visible = ref(false);
const attrs = useAttrs();
const inputAttrs = computed(() =>
  Object.fromEntries(
    Object.entries(attrs).filter(
      ([key]) => key === "id" || key.startsWith("aria-"),
    ),
  ),
);
const rootAttrs = computed(() =>
  Object.fromEntries(
    Object.entries(attrs).filter(
      ([key]) => key !== "id" && !key.startsWith("aria-"),
    ),
  ),
);
</script>

<template>
  <div v-bind="rootAttrs" class="secret-input">
    <input
      v-bind="inputAttrs"
      :value="modelValue ?? ''"
      :type="visible ? 'text' : 'password'"
      :placeholder="placeholder"
      autocomplete="new-password"
      @input="
        emit('update:modelValue', ($event.target as HTMLInputElement).value)
      "
    />
    <button
      type="button"
      class="secret-toggle"
      :aria-label="visible ? '隐藏密钥' : '显示密钥'"
      :title="visible ? '隐藏密钥' : '显示密钥'"
      @click="visible = !visible"
    >
      <EyeOff v-if="visible" />
      <Eye v-else />
    </button>
  </div>
</template>
