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
        <div class="service-state"><span></span> 管理接口</div>
        <div class="account">
          <span>{{ auth.user?.username }}</span
          ><button class="secondary" @click="auth.logout">退出登录</button>
        </div>
      </header>
      <main class="admin-content"><RouterView /></main>
    </div>
  </div>
</template>
