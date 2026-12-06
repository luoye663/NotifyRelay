<script setup lang="ts">
import { onMounted, ref } from "vue";
import LoginPage from "./pages/auth/LoginPage.vue";
import SetupPage from "./pages/auth/SetupPage.vue";
import { useAuthStore } from "./stores/auth";
import AdminLayout from "./layouts/AdminLayout.vue";
import ToastHost from "./components/ToastHost.vue";

const auth = useAuthStore();
const busy = ref(false);
const error = ref("");

onMounted(() => auth.initialize());

async function run(action: () => Promise<void>) {
  busy.value = true;
  error.value = "";
  try {
    await action();
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "请求失败";
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <main v-if="auth.loading" class="loading" aria-live="polite">
    正在加载...
  </main>
  <main v-else-if="!auth.user" class="auth-shell">
    <aside class="brand-panel">
      <img src="/favicon.svg" alt="" width="48" height="48" />
      <div>
        <strong>NotifyRelay</strong>
        <p>通知编排与投递控制台</p>
      </div>
      <div class="auth-signal" aria-hidden="true">
        <span>接入</span><i></i><span>路由</span><i></i><span>投递</span>
      </div>
    </aside>
    <section class="form-panel">
      <SetupPage
        v-if="auth.setupAvailable"
        :busy="busy"
        :error="error"
        :requires-token="auth.setupRequiresToken"
        @submit="
          (username, password, token) =>
            run(() => auth.setup(username, password, token))
        "
      />
      <LoginPage
        v-else
        :busy="busy"
        :error="error"
        :turnstile-enabled="auth.loginConfig.turnstile_enabled"
        :turnstile-site-key="auth.loginConfig.turnstile_site_key"
        @submit="
          (username, password, token) =>
            run(() => auth.login(username, password, token))
        "
      />
    </section>
  </main>
  <AdminLayout v-else />
  <ToastHost />
</template>
