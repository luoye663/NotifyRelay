<script setup lang="ts">
import { ref } from "vue";

const emit = defineEmits<{
  submit: [username: string, password: string, setupToken: string];
}>();
defineProps<{ busy: boolean; error: string; requiresToken: boolean }>();

const username = ref("");
const password = ref("");
const confirmation = ref("");
const setupToken = ref("");

function submit() {
  if (password.value !== confirmation.value) return;
  emit("submit", username.value, password.value, setupToken.value);
}
</script>

<template>
  <form
    class="auth-form"
    :aria-busy="busy"
    :aria-describedby="error ? 'setup-submit-error' : undefined"
    @submit.prevent="submit"
  >
    <header>
      <p class="eyebrow">首次运行</p>
      <h1>初始化 NotifyRelay</h1>
      <p class="subtle">创建首个管理员账户。</p>
    </header>
    <p v-if="error" id="setup-submit-error" class="form-error" role="alert">
      {{ error }}
    </p>
    <label>
      管理员用户名
      <input
        v-model.trim="username"
        name="username"
        autocomplete="username"
        required
        maxlength="128"
      />
    </label>
    <label>
      密码
      <input
        v-model="password"
        name="password"
        type="password"
        autocomplete="new-password"
        required
        minlength="12"
        maxlength="128"
      />
      <small>12 至 128 个字符</small>
    </label>
    <label>
      确认密码
      <input
        v-model="confirmation"
        name="confirmation"
        type="password"
        autocomplete="new-password"
        required
        minlength="12"
        maxlength="128"
        :aria-invalid="
          confirmation && password !== confirmation ? 'true' : undefined
        "
        :aria-describedby="
          confirmation && password !== confirmation
            ? 'setup-password-mismatch'
            : undefined
        "
      />
      <small
        v-if="confirmation && password !== confirmation"
        id="setup-password-mismatch"
        class="field-error"
        >两次输入的密码不一致</small
      >
    </label>
    <label v-if="requiresToken">
      初始化令牌
      <input
        v-model="setupToken"
        name="setup-token"
        type="password"
        autocomplete="off"
        required
      />
    </label>
    <button type="submit" :disabled="busy || password !== confirmation">
      {{ busy ? "正在初始化..." : "创建管理员" }}
    </button>
  </form>
</template>
