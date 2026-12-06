<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { X } from "lucide-vue-next";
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
  selected = ref<AuditItem | null>(null),
  error = ref(""),
  loading = ref(true),
  next = ref(""),
  previous = ref<string[]>([]);
const detailVisible = computed({
  get: () => selected.value !== null,
  set: (visible: boolean) => {
    if (!visible) selected.value = null;
  },
});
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
const hasFilters = computed(() =>
  Boolean(
    filters.value.actor ||
    filters.value.action ||
    filters.value.resource ||
    fromLocal.value ||
    toLocal.value,
  ),
);
let listController: globalThis.AbortController | undefined;
async function load() {
  listController?.abort();
  const controller = new globalThis.AbortController();
  listController = controller;
  loading.value = true;
  try {
    const page = await managementAPI.audit(filters.value, controller.signal);
    if (controller.signal.aborted) return;
    items.value = page.items;
    next.value = page.next_cursor ?? "";
    error.value = "";
  } catch (reason) {
    if (controller.signal.aborted) return;
    error.value = reason instanceof Error ? reason.message : "无法加载审计日志";
  } finally {
    if (listController === controller) listController = undefined;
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
async function clearFilters() {
  filters.value = {
    actor: "",
    action: "",
    resource: "",
    from_ms: "",
    to_ms: "",
    cursor: "",
  };
  fromLocal.value = "";
  toLocal.value = "";
  await apply();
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
onBeforeUnmount(() => listController?.abort());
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
      ><button class="primary">筛选</button
      ><button
        v-if="hasFilters"
        type="button"
        class="secondary"
        @click="clearFilters"
      >
        清除筛选
      </button>
    </form>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    <div class="data-list" role="table" :aria-busy="loading">
      <div class="records-head audit-records-head" role="row">
        <span role="columnheader">时间</span
        ><span role="columnheader">操作</span
        ><span role="columnheader">操作者</span
        ><span role="columnheader">资源</span
        ><span role="columnheader">请求</span
        ><span role="columnheader">摘要</span>
      </div>
      <div v-if="loading && !items.length" class="skeleton-rows">
        <span class="sr-only">正在加载审计记录...</span>
        <div v-for="n in 5" :key="n" class="skeleton-row">
          <div class="skeleton-line skeleton-short"></div>
          <div class="skeleton-line skeleton-wide"></div>
          <div class="skeleton-line skeleton-short"></div>
        </div>
      </div>
      <p v-else-if="!loading && !items.length" class="empty-list">
        暂无审计记录
      </p>
      <div
        v-for="item in items"
        :key="item.id"
        class="audit-row record-clickable"
        role="row"
        tabindex="0"
        @click="selected = item"
        @keydown.enter="selected = item"
        @keydown.space.prevent="selected = item"
      >
        <time data-label="时间" role="cell">{{
          formatDate(item.created_at)
        }}</time
        ><strong data-label="操作" role="cell">{{ item.action }}</strong
        ><span data-label="操作者" role="cell"
          >{{ item.actor_type }} / {{ item.actor_id || "-" }}</span
        ><span data-label="资源" role="cell"
          >{{ item.resource_type }} / {{ item.resource_id || "-" }}</span
        ><code data-label="请求 ID" role="cell">{{
          item.request_id || "-"
        }}</code>
        <code class="audit-summary-preview" data-label="摘要" role="cell">{{
          JSON.stringify(item.summary)
        }}</code>
      </div>
    </div>
    <div class="pagination">
      <button class="secondary" :disabled="!previous.length" @click="back">
        上一页</button
      ><button class="secondary" :disabled="!next" @click="forward">
        下一页
      </button>
    </div>
    <el-dialog
      v-model="detailVisible"
      class="audit-detail-dialog"
      width="760px"
      align-center
      destroy-on-close
      :show-close="false"
    >
      <template #header>
        <header v-if="selected" class="dialog-heading">
          <div>
            <p class="eyebrow">审计详情</p>
            <h2>{{ selected.action }}</h2>
            <code>{{ selected.id }}</code>
          </div>
          <button
            class="icon-button"
            title="关闭"
            aria-label="关闭"
            @click="selected = null"
          >
            <X />
          </button>
        </header>
      </template>
      <section v-if="selected" class="detail-panel">
        <dl class="detail-grid">
          <div>
            <dt>时间</dt>
            <dd>{{ formatDate(selected.created_at) }}</dd>
          </div>
          <div>
            <dt>操作者</dt>
            <dd>{{ selected.actor_type }} / {{ selected.actor_id || "-" }}</dd>
          </div>
          <div>
            <dt>资源</dt>
            <dd>
              {{ selected.resource_type }} / {{ selected.resource_id || "-" }}
            </dd>
          </div>
          <div>
            <dt>请求 ID</dt>
            <dd>
              <code>{{ selected.request_id || "-" }}</code>
            </dd>
          </div>
        </dl>
        <h3>变更摘要</h3>
        <pre class="json-view">{{
          JSON.stringify(selected.summary, null, 2)
        }}</pre>
      </section>
    </el-dialog>
  </section>
</template>
