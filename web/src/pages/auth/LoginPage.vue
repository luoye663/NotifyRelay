<script setup lang="ts">
import { ref } from "vue";

const emit = defineEmits<{ submit: [username: string, password: string] }>();
defineProps<{ busy: boolean; error: string }>();

const username = ref("");
const password = ref("");
</script>

<template>
  <form
    class="auth-form"
    :aria-busy="busy"
    :aria-describedby="error ? 'login-submit-error' : undefined"
    @submit.prevent="emit('submit', username, password)"
  >
    <header>
      <p class="eyebrow">管理控制台</p>
      <h1>登录 NotifyRelay</h1>
      <p class="subtle">使用管理员账户继续。</p>
    </header>
    <p v-if="error" id="login-submit-error" class="form-error" role="alert">
      {{ error }}
    </p>
    <label>
      用户名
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
        autocomplete="current-password"
        required
        minlength="12"
        maxlength="128"
      />
    </label>
    <button type="submit" :disabled="busy">
      {{ busy ? "正在登录..." : "登录" }}
    </button>
  </form>
</template>
