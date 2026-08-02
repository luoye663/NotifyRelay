<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from "vue";
import { RouterLink, RouterView } from "vue-router";
import {
  Activity,
  ArchiveX,
  Boxes,
  FileClock,
  FileText,
  Gauge,
  Menu,
  MessageSquareText,
  Route,
  Send,
  Settings,
  ShieldCheck,
  X,
} from "lucide-vue-next";
import { useAuthStore } from "../stores/auth";

const auth = useAuthStore();
const desktopQuery = globalThis.matchMedia?.("(min-width: 901px)");
const desktop = ref(desktopQuery?.matches ?? true);
const open = ref(desktop.value);
const nav = [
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

function syncViewport(event: { matches: boolean }) {
  desktop.value = event.matches;
  open.value = event.matches;
}

function selectNavigation() {
  if (!desktop.value) open.value = false;
}

onMounted(() => desktopQuery?.addEventListener("change", syncViewport));
onBeforeUnmount(() =>
  desktopQuery?.removeEventListener("change", syncViewport),
);
</script>

<template>
  <div :class="['admin-shell', { 'sidebar-open': open }]">
    <aside v-if="open" class="admin-sidebar">
      <div class="admin-brand">
        <img src="/favicon.svg" alt="" width="26" height="26" /><strong
          >NotifyRelay</strong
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
          v-for="[to, label, icon] in nav"
          :key="to"
          :to="to"
          @click="selectNavigation"
          ><component :is="icon" /><span>{{ label }}</span></RouterLink
        >
      </nav>
    </aside>
    <div v-if="open" class="nav-scrim" @click="open = false"></div>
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
        <div class="account">
          <span>{{ auth.user?.username }}</span
          ><button class="secondary" @click="auth.logout">退出登录</button>
        </div>
      </header>
      <main class="admin-content"><RouterView /></main>
    </div>
  </div>
</template>
