<script setup lang="ts">
import { RouterLink } from "vue-router";
</script>

<template>
  <section class="empty-workspace">
    <div>
      <p class="eyebrow">404 / 页面不存在</p>
      <h1>找不到该页面</h1>
      <p class="subtle">地址可能有误，或页面已经被移除。</p>
      <div class="workspace-commands">
        <RouterLink class="primary" to="/">返回概览</RouterLink>
      </div>
    </div>
  </section>
</template>
