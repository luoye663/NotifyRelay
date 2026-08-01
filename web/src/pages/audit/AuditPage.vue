<script setup lang="ts">
import { onMounted, ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import { managementAPI, type AuditItem } from "../../api/management";
import {
  datetimeLocalFromMillis,
  formatDate,
  millisFromDatetimeLocal,
} from "../../utils/date";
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
  from_ms: String(route.query.from_ms ?? ""),
  to_ms: String(route.query.to_ms ?? ""),
  cursor: String(route.query.cursor ?? ""),
});
const fromLocal = ref(datetimeLocalFromMillis(filters.value.from_ms));
const toLocal = ref(datetimeLocalFromMillis(filters.value.to_ms));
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
  filters.value.from_ms = millisFromDatetimeLocal(fromLocal.value);
  filters.value.to_ms = millisFromDatetimeLocal(toLocal.value);
  if (
    filters.value.from_ms &&
    filters.value.to_ms &&
    Number(filters.value.from_ms) > Number(filters.value.to_ms)
  ) {
    error.value = "开始时间不能晚于结束时间";
    return;
  }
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
      <label
        >Actor<select v-model="filters.actor">
          <option value="">全部 Actor</option>
          <option value="admin">admin</option>
          <option value="api_token">api_token</option>
          <option value="system">system</option>
        </select></label
      ><label>Action<input v-model="filters.action" maxlength="128" /></label
      ><label
        >Resource type<input v-model="filters.resource" maxlength="64" /></label
      ><label>开始时间<input v-model="fromLocal" type="datetime-local" /></label
      ><label>结束时间<input v-model="toLocal" type="datetime-local" /></label
      ><button class="primary">筛选</button>
    </form>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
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
