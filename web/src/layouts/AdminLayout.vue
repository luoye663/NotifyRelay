<script setup lang="ts">
import { ref } from "vue";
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
const open = ref(false);
const nav = [
  ["/", "Dashboard", Gauge],
  ["/channels", "Channels", Send],
  ["/templates", "Templates", FileText],
  ["/routes", "Routes", Route],
  ["/tokens", "Tokens", ShieldCheck],
  ["/messages", "Messages", MessageSquareText],
  ["/deliveries", "Deliveries", Activity],
  ["/dead-letters", "Dead Letters", ArchiveX],
  ["/digests", "Digests", Boxes],
  ["/settings", "Settings", Settings],
  ["/audit", "Audit", FileClock],
] as const;
</script>

<template>
  <div class="admin-shell">
    <aside :class="['admin-sidebar', { open }]">
      <div class="admin-brand">
        <img src="/favicon.svg" alt="" width="26" height="26" /><strong
          >NotifyRelay</strong
        ><button
          class="icon-button mobile-only"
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
          @click="open = false"
          ><component :is="icon" /><span>{{ label }}</span></RouterLink
        >
      </nav>
    </aside>
    <div v-if="open" class="nav-scrim" @click="open = false"></div>
    <div class="admin-main">
      <header class="admin-topbar">
        <button
          class="icon-button mobile-only"
          title="打开导航"
          aria-label="打开导航"
          @click="open = true"
        >
          <Menu />
        </button>
        <div class="service-state"><span></span> Admin API</div>
        <div class="account">
          <span>{{ auth.user?.username }}</span
          ><button class="secondary" @click="auth.logout">退出登录</button>
        </div>
      </header>
      <main class="admin-content"><RouterView /></main>
    </div>
  </div>
</template>
