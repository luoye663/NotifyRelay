<script setup lang="ts">
import { onMounted, ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import { managementAPI, type AuditItem } from "../../api/management";
import { formatDate } from "../../utils/date";
const route = useRoute(),
  router = useRouter(),
  items = ref<AuditItem[]>([]),
  error = ref(""),
  loading = ref(true),
  next = ref(""),
  previous = ref<string[]>([]);
const filters = ref({
  actor: String(route.query.actor ?? ""),
  action: String(route.query.action ?? ""),
  resource: String(route.query.resource ?? ""),
  cursor: String(route.query.cursor ?? ""),
});
async function load() {
  loading.value = true;
  try {
    const page = await managementAPI.audit(filters.value);
    items.value = page.items;
    next.value = page.next_cursor ?? "";
    error.value = "";
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "无法加载审计日志";
  } finally {
    loading.value = false;
  }
}
async function apply(reset = true) {
  if (reset) {
    filters.value.cursor = "";
    previous.value = [];
  }
  await router.replace({
    query: Object.fromEntries(
      Object.entries(filters.value).filter(([, v]) => v),
    ),
  });
  await load();
}
async function forward() {
  previous.value.push(filters.value.cursor);
  filters.value.cursor = next.value;
  await apply(false);
}
async function back() {
  filters.value.cursor = previous.value.pop() ?? "";
  await apply(false);
}
onMounted(load);
</script>
<template>
  <section class="page-workspace">
    <header class="page-heading">
      <div>
        <p class="eyebrow">ACCOUNTABILITY</p>
        <h1>Audit</h1>
      </div>
    </header>
    <form class="filter-bar" @submit.prevent="apply()">
      <select v-model="filters.actor">
        <option value="">全部 Actor</option>
        <option value="admin">admin</option>
        <option value="api_token">api_token</option>
        <option value="system">system</option></select
      ><input v-model="filters.action" placeholder="Action" /><input
        v-model="filters.resource"
        placeholder="Resource type"
      /><button class="primary">筛选</button>
    </form>
    <p v-if="error" class="form-error">{{ error }}</p>
    <div class="data-list">
      <p v-if="!loading && !items.length" class="empty-list">暂无审计记录</p>
      <div v-for="item in items" :key="item.id" class="audit-row">
        <time>{{ formatDate(item.created_at) }}</time
        ><strong>{{ item.action }}</strong
        ><span>{{ item.actor_type }} / {{ item.actor_id || "-" }}</span
        ><span>{{ item.resource_type }} / {{ item.resource_id || "-" }}</span
        ><code>{{ item.request_id || "-" }}</code>
        <pre>{{ JSON.stringify(item.summary) }}</pre>
      </div>
    </div>
    <div class="pagination">
      <button class="secondary" :disabled="!previous.length" @click="back">
        上一页</button
      ><button class="secondary" :disabled="!next" @click="forward">
        下一页
      </button>
    </div>
  </section>
</template>
