<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { RouterLink, RouterView, useRoute } from "vue-router";
import {
  Activity,
  ArchiveX,
  Boxes,
  FileClock,
  FileText,
  Gauge,
  Menu,
  MessageSquareText,
  LogOut,
  Route,
  Send,
  Settings,
  ShieldCheck,
  X,
} from "lucide-vue-next";
import { useAuthStore } from "../stores/auth";

const auth = useAuthStore();
const route = useRoute();
const desktopQuery = globalThis.matchMedia?.("(min-width: 901px)");
const desktop = ref(desktopQuery?.matches ?? true);
const open = ref(desktop.value);
const navigation = [
  ["/", "概览", Gauge],
  ["/channels", "通知通道", Send],
  ["/templates", "消息模板", FileText],
  ["/routes", "路由规则", Route],
  ["/tokens", "访问令牌", ShieldCheck],
  ["/messages", "消息记录", MessageSquareText],
  ["/deliveries", "投递任务", Activity],
  ["/dead-letters", "死信任务", ArchiveX],
  ["/digests", "摘要桶", Boxes],
  ["/settings", "系统设置", Settings],
  ["/audit", "审计日志", FileClock],
] as const;
const routeLabels = new Map<string, string>(
  navigation.map(([to, label]) => [to, label]),
);
const currentSection = computed(() => {
  const exact = routeLabels.get(route.path);
  if (exact) return exact;
  const parent = [...routeLabels.entries()].find(
    ([path]) => path !== "/" && route.path.startsWith(`${path}/`),
  );
  return parent?.[1] ?? "控制台";
});

function syncViewport(event: { matches: boolean }) {
  desktop.value = event.matches;
  open.value = event.matches;
}

function selectNavigation() {
  if (!desktop.value) open.value = false;
}

function handleKeydown(event: { key: string }) {
  if (event.key === "Escape" && open.value && !desktop.value) {
    open.value = false;
  }
}

onMounted(() => {
  desktopQuery?.addEventListener("change", syncViewport);
  globalThis.addEventListener("keydown", handleKeydown);
});
onBeforeUnmount(() => {
  desktopQuery?.removeEventListener("change", syncViewport);
  globalThis.removeEventListener("keydown", handleKeydown);
});
</script>

<template>
  <div :class="['admin-shell', { 'sidebar-open': open }]">
    <a class="skip-link" href="#main-content">跳到主要内容</a>
    <aside v-if="open" class="admin-sidebar" aria-label="主导航">
      <div class="admin-brand">
        <span class="brand-mark"
          ><img src="/favicon.svg" alt="" width="26" height="26"
        /></span>
        <span class="brand-name"
          ><strong>NotifyRelay</strong><small>交换台</small></span
        ><button
          class="icon-button"
          title="关闭导航"
          aria-label="关闭导航"
          @click="open = false"
        >
          <X />
        </button>
      </div>
      <nav aria-label="管理端导航">
        <RouterLink
          v-for="[to, label, icon] in navigation"
          :key="to"
          :to="to"
          @click="selectNavigation"
          ><span class="nav-port"><component :is="icon" /></span
          ><span>{{ label }}</span></RouterLink
        >
      </nav>
      <footer class="sidebar-status">
        <span aria-hidden="true"></span>
        <div><strong>本地实例</strong><small>服务已连接</small></div>
      </footer>
    </aside>
    <button
      v-if="open"
      class="nav-scrim"
      aria-label="关闭导航"
      @click="open = false"
    ></button>
    <div class="admin-main">
      <header class="admin-topbar">
        <button
          v-if="!open"
          class="icon-button"
          title="打开导航"
          aria-label="打开导航"
          @click="open = true"
        >
          <Menu />
        </button>
        <div class="topbar-context">
          <span>NotifyRelay</span><strong>{{ currentSection }}</strong>
        </div>
        <div class="account">
          <span class="account-avatar" aria-hidden="true">{{
            auth.user?.username?.slice(0, 1).toUpperCase()
          }}</span>
          <span>{{ auth.user?.username }}</span
          ><button
            class="icon-button logout-button"
            title="退出登录"
            aria-label="退出登录"
            @click="auth.logout"
          >
            <LogOut />
          </button>
        </div>
      </header>
      <main id="main-content" class="admin-content" tabindex="-1">
        <RouterView />
      </main>
    </div>
  </div>
</template>
