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
        <p class="eyebrow">系统 / 审计</p>
        <h1>审计日志</h1>
        <p class="page-intro">追踪管理操作、资源变更与对应请求。</p>
      </div>
    </header>
    <form class="filter-bar" @submit.prevent="apply()">
      <label
        >操作者<select v-model="filters.actor">
          <option value="">全部操作者</option>
          <option value="admin">admin</option>
          <option value="api_token">api_token</option>
          <option value="system">system</option>
        </select></label
      ><label>操作<input v-model="filters.action" maxlength="128" /></label
      ><label>资源类型<input v-model="filters.resource" maxlength="64" /></label
      ><label>开始时间<input v-model="fromLocal" type="datetime-local" /></label
      ><label>结束时间<input v-model="toLocal" type="datetime-local" /></label
      ><button class="primary">筛选</button>
    </form>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    <div class="data-list">
      <div class="records-head audit-records-head" aria-hidden="true">
        <span>时间</span><span>操作</span><span>操作者</span><span>资源</span>
      </div>
      <p v-if="!loading && !items.length" class="empty-list">暂无审计记录</p>
      <div v-for="item in items" :key="item.id" class="audit-row">
        <time data-label="时间">{{ formatDate(item.created_at) }}</time
        ><strong data-label="操作">{{ item.action }}</strong
        ><span data-label="操作者"
          >{{ item.actor_type }} / {{ item.actor_id || "-" }}</span
        ><span data-label="资源"
          >{{ item.resource_type }} / {{ item.resource_id || "-" }}</span
        ><code data-label="请求 ID">{{ item.request_id || "-" }}</code>
        <pre data-label="摘要">{{ JSON.stringify(item.summary, null, 2) }}</pre>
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
