<script setup lang="ts">
import { onMounted, ref } from "vue";
import LoginPage from "./pages/auth/LoginPage.vue";
import SetupPage from "./pages/auth/SetupPage.vue";
import { useAuthStore } from "./stores/auth";
import NewChannelPage from "./pages/channels/NewChannelPage.vue";
import TemplatesPage from "./pages/templates/TemplatesPage.vue";
import TokensPage from "./pages/tokens/TokensPage.vue";
import RoutesPage from "./pages/routes/RoutesPage.vue";
import DeliveriesPage from "./pages/deliveries/DeliveriesPage.vue";
import DigestsPage from "./pages/digests/DigestsPage.vue";
import DigestDashboard from "./pages/dashboard/DigestDashboard.vue";

const auth = useAuthStore();
const busy = ref(false);
const error = ref("");
const view = ref<
  | "home"
  | "new-channel"
  | "templates"
  | "routes"
  | "tokens"
  | "deliveries"
  | "digests"
>("home");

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
      <div class="signal-lines" aria-hidden="true">
        <span></span><span></span><span></span>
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
        @submit="
          (username, password) => run(() => auth.login(username, password))
        "
      />
    </section>
  </main>
  <main v-else class="console-shell">
    <header class="console-bar">
      <div class="console-brand">
        <img src="/favicon.svg" alt="" width="28" height="28" /><strong
          >NotifyRelay</strong
        >
      </div>
      <div class="account">
        <span>{{ auth.user.username }}</span
        ><button class="secondary" :disabled="busy" @click="run(auth.logout)">
          退出登录
        </button>
      </div>
    </header>
    <section v-if="view === 'home'" class="empty-workspace">
      <p class="eyebrow">ADMIN CONSOLE</p>
      <h1>系统已就绪</h1>
      <DigestDashboard />
      <div class="workspace-commands">
        <button class="primary" @click="view = 'new-channel'">管理通道</button
        ><button class="secondary" @click="view = 'templates'">管理模板</button
        ><button class="secondary" @click="view = 'routes'">管理路由</button
        ><button class="secondary" @click="view = 'tokens'">API Token</button>
        <button class="secondary" @click="view = 'deliveries'">投递任务</button>
        <button class="secondary" @click="view = 'digests'">摘要桶</button>
      </div>
    </section>
    <NewChannelPage v-else-if="view === 'new-channel'" @close="view = 'home'" />
    <TemplatesPage v-else-if="view === 'templates'" @close="view = 'home'" />
    <RoutesPage v-else-if="view === 'routes'" @close="view = 'home'" />
    <TokensPage v-else-if="view === 'tokens'" @close="view = 'home'" />
    <DeliveriesPage v-else-if="view === 'deliveries'" @close="view = 'home'" />
    <DigestsPage v-else @close="view = 'home'" />
  </main>
</template>
