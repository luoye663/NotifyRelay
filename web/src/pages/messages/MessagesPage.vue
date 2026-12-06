<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { X } from "lucide-vue-next";
import { useRoute, useRouter } from "vue-router";
import { managementAPI, type MessageItem } from "../../api/management";
import { useEventInvalidation } from "../../api/events";
import {
  datetimeLocalFromMillis,
  formatDate,
  millisFromDatetimeLocal,
} from "../../utils/date";
import { displayStatus } from "../../utils/display";
import { confirmAction } from "../../utils/confirm";
const route = useRoute(),
  router = useRouter();
const items = ref<MessageItem[]>([]),
  selected = ref<MessageItem>(),
  loading = ref(true),
  detailLoading = ref(false),
  error = ref(""),
  detailError = ref(""),
  next = ref(""),
  previous = ref<string[]>([]);
let listController: globalThis.AbortController | undefined;
let detailController: globalThis.AbortController | undefined;
const filters = ref({
  q: String(route.query.q ?? ""),
  status: String(route.query.status ?? ""),
  level: String(route.query.level ?? ""),
  source: String(route.query.source ?? ""),
  route_key: String(route.query.route_key ?? ""),
  from_ms: String(route.query.from_ms ?? ""),
  to_ms: String(route.query.to_ms ?? ""),
  cursor: String(route.query.cursor ?? ""),
});
const fromLocal = ref(datetimeLocalFromMillis(filters.value.from_ms));
const toLocal = ref(datetimeLocalFromMillis(filters.value.to_ms));
const hasFilters = computed(() =>
  Boolean(
    filters.value.q ||
    filters.value.status ||
    filters.value.level ||
    filters.value.source ||
    filters.value.route_key ||
    fromLocal.value ||
    toLocal.value,
  ),
);
const detailVisible = computed({
  get: () => Boolean(selected.value),
  set: (visible: boolean) => {
    if (!visible) {
      detailController?.abort();
      detailLoading.value = false;
      selected.value = undefined;
    }
  },
});
function truncateContent(value = "", maxLength = 80) {
  const characters = Array.from(value.trim());
  return characters.length > maxLength
    ? `${characters.slice(0, maxLength).join("")}...`
    : characters.join("");
}
async function load(showLoading = true) {
  listController?.abort();
  const controller = new globalThis.AbortController();
  listController = controller;
  if (showLoading) loading.value = true;
  try {
    const page = await managementAPI.messages(filters.value, controller.signal);
    if (controller.signal.aborted) return;
    items.value = page.items;
    next.value = page.next_cursor ?? "";
    error.value = "";
  } catch (reason) {
    if (controller.signal.aborted) return;
    error.value = reason instanceof Error ? reason.message : "无法加载消息";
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
    q: "",
    status: "",
    level: "",
    source: "",
    route_key: "",
    from_ms: "",
    to_ms: "",
    cursor: "",
  };
  fromLocal.value = "";
  toLocal.value = "";
  await apply();
}
async function nextPage() {
  previous.value.push(filters.value.cursor);
  filters.value.cursor = next.value;
  await apply(false);
}
async function prevPage() {
  filters.value.cursor = previous.value.pop() ?? "";
  await apply(false);
}
async function inspect(item: MessageItem) {
  detailController?.abort();
  const controller = new globalThis.AbortController();
  detailController = controller;
  detailError.value = "";
  selected.value = item;
  detailLoading.value = true;
  try {
    const detail = await managementAPI.message(item.id, controller.signal);
    if (controller.signal.aborted) return;
    selected.value = detail;
  } catch (reason) {
    if (controller.signal.aborted) return;
    detailError.value =
      reason instanceof Error ? reason.message : "无法加载消息详情";
  } finally {
    if (detailController === controller) {
      detailController = undefined;
      detailLoading.value = false;
    }
  }
}
async function cancel() {
  if (!selected.value) return;
  if (
    !(await confirmAction(
      "确认取消此消息及尚未处理的投递？已发送内容不会撤回。",
      {
        title: "取消消息",
        confirmButtonText: "取消消息",
        type: "error",
      },
    ))
  )
    return;
  try {
    await managementAPI.cancelMessage(selected.value.id);
    selected.value = undefined;
    await load();
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "取消失败";
  }
}
onMounted(() => load(true));
onBeforeUnmount(() => {
  listController?.abort();
  detailController?.abort();
});
useEventInvalidation(() => load(false), {
  events: ["delivery.updated", "queue.stats.updated"],
  refreshOnInitialOpen: false,
});
</script>
<template>
  <section class="page-workspace messages-workspace">
    <header class="page-heading">
      <div>
        <p class="eyebrow">运行记录 / 消息</p>
        <h1>消息记录</h1>
        <p class="page-intro">检查消息如何进入路由，以及最终产生了哪些投递。</p>
      </div>
    </header>
    <form class="filter-bar" @submit.prevent="apply()">
      <label
        >关键词<input
          v-model="filters.q"
          maxlength="200"
          placeholder="标题、正文或来源"
          aria-label="全文搜索"
      /></label>
      <label
        >状态<select v-model="filters.status" aria-label="状态">
          <option value="">全部状态</option>
          <option
            v-for="s in [
              'accepted',
              'routed',
              'aggregated',
              'no_route',
              'completed',
              'partial',
              'failed',
              'cancelled',
            ]"
            :key="s"
          >
            {{ displayStatus(s) }}
          </option>
        </select></label
      >
      <label
        >级别<select v-model="filters.level" aria-label="级别">
          <option value="">全部级别</option>
          <option
            v-for="s in [
              'debug',
              'info',
              'success',
              'warning',
              'error',
              'critical',
            ]"
            :key="s"
          >
            {{ displayStatus(s) }}
          </option>
        </select></label
      >
      <label
        >来源<input
          v-model="filters.source"
          placeholder="来源"
          aria-label="来源"
      /></label>
      <label
        >路由键<input
          v-model="filters.route_key"
          placeholder="路由键"
          aria-label="路由键"
      /></label>
      <label>开始时间<input v-model="fromLocal" type="datetime-local" /></label>
      <label>结束时间<input v-model="toLocal" type="datetime-local" /></label>
      <button class="primary">筛选</button>
      <button
        v-if="hasFilters"
        type="button"
        class="secondary"
        @click="clearFilters"
      >
        清除筛选
      </button>
    </form>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    <p v-if="detailError" class="form-error" role="alert">
      {{ detailError }}
    </p>
    <div class="data-list" role="table" :aria-busy="loading">
      <div class="records-head message-records-head" role="row">
        <span role="columnheader">级别</span
        ><span role="columnheader">消息</span
        ><span role="columnheader">消息内容</span
        ><span role="columnheader">来源</span
        ><span role="columnheader">状态</span
        ><span role="columnheader">接入时间</span
        ><span role="columnheader">消息 ID</span>
      </div>
      <div v-if="loading && !items.length" class="skeleton-rows">
        <span class="sr-only">正在加载消息...</span>
        <div v-for="n in 5" :key="n" class="skeleton-row">
          <div class="skeleton-line skeleton-badge"></div>
          <div class="skeleton-line skeleton-wide"></div>
          <div class="skeleton-line skeleton-short"></div>
        </div>
      </div>
      <p v-else-if="!loading && !items.length" class="empty-list">
        没有匹配消息
      </p>
      <button
        v-for="item in items"
        :key="item.id"
        class="data-row selectable message-record-row"
        role="row"
        @click="inspect(item)"
      >
        <span
          :class="['token-status', 'status-badge', `level-${item.level}`]"
          data-label="级别"
          role="cell"
          >{{ displayStatus(item.level) }}</span
        ><strong data-label="消息" role="cell">{{
          item.title || "(无标题)"
        }}</strong
        ><span
          class="message-content-preview"
          data-label="消息内容"
          role="cell"
          :title="item.content || undefined"
          >{{ truncateContent(item.content) || "-" }}</span
        ><span data-label="来源" role="cell">{{ item.source || "-" }}</span
        ><span
          :class="['token-status', 'record-status', `status-${item.status}`]"
          data-label="状态"
          role="cell"
          >{{ displayStatus(item.status) }}</span
        ><time data-label="接入时间" role="cell">{{
          formatDate(item.created_at)
        }}</time
        ><code data-label="消息 ID" role="cell">{{ item.id }}</code>
      </button>
    </div>
    <div class="pagination">
      <button class="secondary" :disabled="!previous.length" @click="prevPage">
        上一页</button
      ><button class="secondary" :disabled="!next" @click="nextPage">
        下一页
      </button>
    </div>
    <el-dialog
      v-model="detailVisible"
      class="message-detail-dialog"
      width="860px"
      align-center
      destroy-on-close
      :show-close="false"
    >
      <template #header>
        <header v-if="selected" class="dialog-heading">
          <div>
            <p class="eyebrow">消息详情</p>
            <h2>{{ selected.title || "(无标题)" }}</h2>
            <code>{{ selected.id }}</code>
          </div>
          <button
            class="icon-button"
            title="关闭"
            aria-label="关闭"
            @click="selected = undefined"
          >
            <X />
          </button>
        </header>
      </template>
      <div v-if="selected" class="detail-panel">
        <p class="message-content">{{ selected.content }}</p>
        <dl class="detail-grid">
          <div>
            <dt>状态</dt>
            <dd>
              <span :class="['token-status', `status-${selected.status}`]">{{
                displayStatus(selected.status)
              }}</span>
            </dd>
          </div>
          <div>
            <dt>来源</dt>
            <dd>{{ selected.source || "-" }}</dd>
          </div>
          <div>
            <dt>路由键</dt>
            <dd>{{ selected.route_key || "-" }}</dd>
          </div>
          <div>
            <dt>请求 ID</dt>
            <dd>
              <code>{{ selected.request_id }}</code>
            </dd>
          </div>
        </dl>
        <h3>关联投递</h3>
        <div class="data-list" :aria-busy="detailLoading">
          <p
            v-if="detailLoading && !selected.deliveries?.length"
            class="empty-list"
          >
            正在加载关联投递...
          </p>
          <div
            v-for="delivery in selected.deliveries"
            :key="String(delivery.id)"
            class="data-row"
          >
            <code>{{ delivery.id }}</code
            ><span>{{ delivery.channel_name }}</span
            ><span
              :class="['token-status', `status-${String(delivery.status)}`]"
              >{{ displayStatus(String(delivery.status)) }}</span
            >
          </div>
          <p
            v-if="!detailLoading && !selected.deliveries?.length"
            class="empty-list"
          >
            无直接投递
          </p>
        </div>
        <h3>摘要目标</h3>
        <pre class="json-view">{{
          JSON.stringify(selected.digest_targets ?? [], null, 2)
        }}</pre>
        <footer class="detail-actions">
          <button
            v-if="['accepted', 'routed', 'no_route'].includes(selected.status)"
            class="danger-command"
            @click="cancel"
          >
            取消消息
          </button>
        </footer>
      </div>
    </el-dialog>
  </section>
</template>
