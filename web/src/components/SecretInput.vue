<script setup lang="ts">
import { ref } from "vue";
import { Eye, EyeOff } from "lucide-vue-next";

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
