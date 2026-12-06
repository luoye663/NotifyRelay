<script setup lang="ts">
import {
  computed,
  nextTick,
  onBeforeUnmount,
  onMounted,
  ref,
  watchEffect,
} from "vue";
import type { Component } from "vue";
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
  Monitor,
  Moon,
  LogOut,
  PanelLeftClose,
  PanelLeftOpen,
  Route,
  Send,
  Settings,
  ShieldCheck,
  Sun,
  X,
} from "lucide-vue-next";
import { useAuthStore } from "../stores/auth";
import { isRouteLoading, prefetchRoute } from "../router";
import { useTheme } from "../composables/useTheme";

const auth = useAuthStore();
const route = useRoute();
const { mode: themeMode, label: themeLabel, cycleMode } = useTheme();
const desktopQuery = globalThis.matchMedia?.("(min-width: 901px)");
const desktop = ref(desktopQuery?.matches ?? true);
const open = ref(desktop.value);
interface FocusableElement {
  focus(): void;
}
interface SidebarElement extends FocusableElement {
  querySelector(selector: string): FocusableElement | null;
  querySelectorAll(selector: string): Iterable<FocusableElement>;
}
const sidebar = ref<SidebarElement>();
const menuButton = ref<FocusableElement>();
type NavigationItem = readonly [string, string, Component];
interface NavigationGroup {
  label: string;
  items: readonly NavigationItem[];
}
const navigationGroups: readonly NavigationGroup[] = [
  {
    label: "工作台",
    items: [["/", "概览", Gauge]],
  },
  {
    label: "编排",
    items: [
      ["/channels", "通知通道", Send],
      ["/templates", "消息模板", FileText],
      ["/routes", "路由规则", Route],
      ["/tokens", "访问令牌", ShieldCheck],
    ],
  },
  {
    label: "运行记录",
    items: [
      ["/messages", "消息记录", MessageSquareText],
      ["/deliveries", "投递任务", Activity],
      ["/dead-letters", "死信任务", ArchiveX],
      ["/digests", "摘要桶", Boxes],
    ],
  },
  {
    label: "系统",
    items: [
      ["/settings", "系统设置", Settings],
      ["/audit", "审计日志", FileClock],
    ],
  },
] as const;
const navigation = navigationGroups.flatMap((group) => group.items);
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
watchEffect(() => {
  globalThis.document.title = `${currentSection.value} · NotifyRelay`;
});

function syncViewport(event: { matches: boolean }) {
  desktop.value = event.matches;
  open.value = event.matches;
}

async function toggleNavigation() {
  open.value = !open.value;
  if (open.value && !desktop.value) {
    await nextTick();
    sidebar.value?.querySelector("a")?.focus();
  }
}

function closeMobileNavigation() {
  if (desktop.value || !open.value) return;
  open.value = false;
  nextTick(() => menuButton.value?.focus());
}

function selectNavigation() {
  closeMobileNavigation();
}

function handleKeydown(event: {
  key: string;
  shiftKey: boolean;
  preventDefault(): void;
}) {
  if (event.key === "Escape" && open.value && !desktop.value) {
    closeMobileNavigation();
    return;
  }
  if (event.key !== "Tab" || desktop.value || !open.value || !sidebar.value)
    return;
  const focusable = [
    ...sidebar.value.querySelectorAll(
      'a[href], button:not([disabled]), [tabindex]:not([tabindex="-1"])',
    ),
  ];
  if (!focusable.length) return;
  const first = focusable[0];
  const last = focusable[focusable.length - 1];
  if (
    event.shiftKey &&
    (globalThis.document.activeElement as unknown) === first
  ) {
    event.preventDefault();
    last?.focus();
  } else if (
    !event.shiftKey &&
    (globalThis.document.activeElement as unknown) === last
  ) {
    event.preventDefault();
    first?.focus();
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
  <div
    :class="[
      'admin-shell',
      { 'sidebar-open': open, 'sidebar-collapsed': desktop && !open },
    ]"
  >
    <a class="skip-link" href="#main-content">跳到主要内容</a>
    <aside
      v-if="desktop || open"
      ref="sidebar"
      class="admin-sidebar"
      aria-label="主导航"
      :aria-modal="!desktop && open ? 'true' : undefined"
    >
      <div class="admin-brand">
        <span class="brand-mark"
          ><img src="/favicon.svg" alt="" width="26" height="26"
        /></span>
        <span v-if="open" class="brand-name"
          ><strong>NotifyRelay</strong><small>交换台</small></span
        ><button
          class="icon-button"
          :title="desktop ? (open ? '收起导航' : '展开导航') : '关闭导航'"
          :aria-label="desktop ? (open ? '收起导航' : '展开导航') : '关闭导航'"
          @click="toggleNavigation"
        >
          <X v-if="!desktop" />
          <PanelLeftClose v-else-if="open" />
          <PanelLeftOpen v-else />
        </button>
      </div>
      <nav aria-label="管理端导航">
        <section v-for="group in navigationGroups" :key="group.label">
          <h2 v-if="open">{{ group.label }}</h2>
          <RouterLink
            v-for="[to, label, icon] in group.items"
            :key="to"
            :to="to"
            :title="open ? undefined : label"
            @mouseenter="prefetchRoute(to)"
            @focus="prefetchRoute(to)"
            @click="selectNavigation"
            ><span class="nav-port"><component :is="icon" /></span
            ><span v-if="open">{{ label }}</span></RouterLink
          >
        </section>
      </nav>
      <footer v-if="open" class="sidebar-status">
        <span aria-hidden="true"></span>
        <div><strong>本地实例</strong><small>管理会话可用</small></div>
      </footer>
    </aside>
    <button
      v-if="open"
      class="nav-scrim"
      aria-label="关闭导航"
      @click="closeMobileNavigation"
    ></button>
    <div class="admin-main">
      <div
        v-if="isRouteLoading"
        class="route-progress-bar"
        role="progressbar"
        aria-label="页面加载中"
      ></div>
      <header class="admin-topbar">
        <button
          v-if="!open"
          ref="menuButton"
          class="icon-button"
          title="打开导航"
          aria-label="打开导航"
          :aria-expanded="open"
          @click="toggleNavigation"
        >
          <Menu />
        </button>
        <div class="topbar-context">
          <span>工作区</span><strong>{{ currentSection }}</strong>
        </div>
        <div class="topbar-actions">
          <button
            type="button"
            class="icon-button theme-toggle"
            :title="themeLabel"
            :aria-label="themeLabel"
            @click="cycleMode"
          >
            <Sun v-if="themeMode === 'light'" />
            <Moon v-else-if="themeMode === 'dark'" />
            <Monitor v-else />
          </button>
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
        </div>
      </header>
      <main id="main-content" class="admin-content" tabindex="-1">
        <RouterView />
      </main>
    </div>
  </div>
</template>
