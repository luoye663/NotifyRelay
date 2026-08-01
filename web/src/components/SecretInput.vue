<script setup lang="ts">
import { ref } from "vue";

defineProps<{ modelValue?: string; placeholder?: string }>();
const emit = defineEmits<{ "update:modelValue": [value: string] }>();
const visible = ref(false);
</script>

<template>
  <div class="secret-input">
    <input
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
      :aria-label="visible ? '隐藏密钥' : '显示密钥'"
      :title="visible ? '隐藏密钥' : '显示密钥'"
      @click="visible = !visible"
    >
      {{ visible ? "隐藏" : "显示" }}
    </button>
  </div>
</template>
