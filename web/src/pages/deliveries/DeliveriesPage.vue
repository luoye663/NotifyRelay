<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { X } from "lucide-vue-next";
import { useRoute, useRouter } from "vue-router";
import { deliveryAPI, type Delivery } from "../../deliveries/api";
import { useEventInvalidation } from "../../api/events";
import {
  datetimeLocalFromMillis,
  formatDate,
  millisFromDatetimeLocal,
} from "../../utils/date";
import { displayStatus } from "../../utils/display";
import { confirmAction } from "../../utils/confirm";

defineEmits<{ close: [] }>();
const props = withDefaults(defineProps<{ initialMode?: "all" | "dead" }>(), {
  initialMode: "all",
});
const route = useRoute(),
  router = useRouter();
const mode = ref<"all" | "dead">(props.initialMode);
const items = ref<Delivery[]>([]);
const selected = ref<Delivery | null>(null);
const checked = ref<string[]>([]);
const busy = ref(false);
const loading = ref(true);
const detailLoading = ref(false);
const error = ref("");
const detailError = ref("");
const nextCursor = ref("");
const previous = ref<string[]>([]);
const filters = ref({
  status: String(route.query.status ?? ""),
  channel: String(route.query.channel ?? ""),
  provider: String(route.query.provider ?? ""),
  from_ms: String(route.query.from_ms ?? ""),
  to_ms: String(route.query.to_ms ?? ""),
  cursor: String(route.query.cursor ?? ""),
});
const fromLocal = ref(datetimeLocalFromMillis(filters.value.from_ms));
const toLocal = ref(datetimeLocalFromMillis(filters.value.to_ms));
const hasFilters = computed(() =>
  Boolean(
    filters.value.status ||
    filters.value.channel ||
    filters.value.provider ||
    fromLocal.value ||
    toLocal.value,
  ),
);
const detailVisible = computed({
  get: () => selected.value !== null,
  set: (visible: boolean) => {
    if (!visible) {
      detailController?.abort();
      detailLoading.value = false;
      selected.value = null;
    }
  },
});
const errorGroups = computed(() =>
  Object.entries(
    items.value.reduce<Record<string, number>>((all, item) => {
      const key = item.last_error_code || "UNKNOWN";
      all[key] = (all[key] ?? 0) + 1;
      return all;
    }, {}),
  ),
);
let fallbackTimer = 0;
let mounted = false;
let listController: globalThis.AbortController | undefined;
let detailController: globalThis.AbortController | undefined;

function truncateText(value = "", maxLength = 48) {
  const characters = Array.from(value.trim());
  return characters.length > maxLength
    ? `${characters.slice(0, maxLength).join("")}...`
    : characters.join("");
}

function resultLabel(item: Delivery) {
  if (item.last_http_status) return `HTTP ${item.last_http_status}`;
  if (item.last_error_code) return item.last_error_code;
  return (
    {
      succeeded: "发送成功",
      pending: "等待发送",
      processing: "正在发送",
      retry: "等待重试",
      cancelled: "已取消",
      skipped: "已跳过",
      dead: "投递失败",
    }[item.status] ?? "-"
  );
}

function resultDetail(item: Delivery) {
  const parts = [];
  if (item.last_http_status && item.last_error_code)
    parts.push(item.last_error_code);
  if (item.last_error_message) parts.push(item.last_error_message);
  return truncateText(parts.join(" · "));
}

function keyTime(item: Delivery) {
  if (item.completed_at) return { label: "完成", value: item.completed_at };
  if (item.status === "retry")
    return { label: "下次重试", value: item.available_at };
  if (item.status === "pending")
    return { label: "计划发送", value: item.available_at };
  if (item.first_attempt_at)
    return { label: "首次尝试", value: item.first_attempt_at };
  return { label: "创建", value: item.created_at || item.available_at };
}

async function load(showLoading = false) {
  listController?.abort();
  const controller = new globalThis.AbortController();
  listController = controller;
  if (showLoading) loading.value = true;
  try {
    const page = await deliveryAPI.list(
      mode.value === "dead",
      filters.value,
      controller.signal,
    );
    if (controller.signal.aborted) return;
    items.value = page.items;
    nextCursor.value = page.next_cursor ?? "";
    error.value = "";
    if (
      selected.value &&
      ["pending", "processing", "retry"].includes(selected.value.status)
    ) {
      const currentID = selected.value.id;
      const detail = await deliveryAPI.get(currentID, controller.signal);
      if (!controller.signal.aborted && selected.value?.id === currentID) {
        selected.value = detail;
      }
    }
  } catch (reason) {
    if (controller.signal.aborted) return;
    error.value = reason instanceof Error ? reason.message : "无法加载投递任务";
  } finally {
    if (listController === controller) listController = undefined;
    loading.value = false;
  }
}
function scheduleFallback() {
  globalThis.clearTimeout(fallbackTimer);
  if (!mounted || connected.value || globalThis.document?.hidden) return;
  fallbackTimer = globalThis.setTimeout(async () => {
    if (!mounted || connected.value || globalThis.document?.hidden) return;
    await load(false);
    scheduleFallback();
  }, 5000);
}
function handleVisibilityChange() {
  if (globalThis.document?.hidden) {
    globalThis.clearTimeout(fallbackTimer);
  } else if (mounted && !connected.value) {
    void load(false).then(scheduleFallback);
  }
}
async function switchMode(value: "all" | "dead") {
  await router.push(value === "dead" ? "/dead-letters" : "/deliveries");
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
  const before = route.fullPath;
  await router.replace({
    query: Object.fromEntries(
      Object.entries(filters.value).filter(([, value]) => value),
    ),
  });
  if (route.fullPath === before) {
    await load(true);
  }
}
async function clearFilters() {
  filters.value = {
    status: "",
    channel: "",
    provider: "",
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
  filters.value.cursor = nextCursor.value;
  await apply(false);
}
async function previousPage() {
  filters.value.cursor = previous.value.pop() ?? "";
  await apply(false);
}
async function inspect(item: Delivery) {
  detailController?.abort();
  const controller = new globalThis.AbortController();
  detailController = controller;
  detailError.value = "";
  selected.value = item;
  detailLoading.value = true;
  try {
    const detail = await deliveryAPI.get(item.id, controller.signal);
    if (controller.signal.aborted) return;
    selected.value = detail;
  } catch (reason) {
    if (controller.signal.aborted) return;
    detailError.value =
      reason instanceof Error ? reason.message : "无法加载投递详情";
  } finally {
    if (detailController === controller) {
      detailController = undefined;
      detailLoading.value = false;
    }
  }
}
async function act(item: Delivery, action: "retry-now" | "replay" | "cancel") {
  if (
    (action === "cancel" || action === "replay") &&
    !(await confirmAction(
      action === "cancel"
        ? "确认取消此投递？处理中任务的旧 Worker 结果将被忽略。"
        : "确认创建一个新的重放投递？",
      {
        title: action === "cancel" ? "取消投递" : "重放投递",
        confirmButtonText: action === "cancel" ? "取消投递" : "创建重放",
        type: action === "cancel" ? "error" : "warning",
      },
    ))
  )
    return;
  busy.value = true;
  error.value = "";
  try {
    await deliveryAPI.action(item.id, action);
    selected.value = null;
    await load();
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "操作失败";
  } finally {
    busy.value = false;
  }
}
async function batch(action: "replay" | "cancel") {
  if (!checked.value.length) return;
  if (
    !(await confirmAction(
      `确认${action === "replay" ? "重放" : "取消"}所选 ${checked.value.length} 条死信？`,
      {
        title: action === "replay" ? "批量重放死信" : "批量取消死信",
        confirmButtonText: action === "replay" ? "重放所选" : "取消所选",
        type: action === "cancel" ? "error" : "warning",
      },
    ))
  )
    return;
  busy.value = true;
  try {
    await deliveryAPI.batch(checked.value, action);
    checked.value = [];
    await load();
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "批量操作失败";
  } finally {
    busy.value = false;
  }
}
function toggle(id: string, value: boolean) {
  checked.value = value
    ? [...new Set([...checked.value, id])]
    : checked.value.filter((item) => item !== id);
}
const connected =
  useEventInvalidation(() => load(false), {
    events: ["delivery.updated", "channel.test.updated"],
    refreshOnInitialOpen: false,
  }) ?? ref(false);
watch(connected, (isConnected) => {
  if (isConnected) globalThis.clearTimeout(fallbackTimer);
  else scheduleFallback();
});
onMounted(async () => {
  mounted = true;
  globalThis.document?.addEventListener(
    "visibilitychange",
    handleVisibilityChange,
  );
  await load(true);
  scheduleFallback();
});
onBeforeUnmount(() => {
  mounted = false;
  globalThis.document?.removeEventListener(
    "visibilitychange",
    handleVisibilityChange,
  );
  globalThis.clearTimeout(fallbackTimer);
  listController?.abort();
  detailController?.abort();
});
watch(
  () => route.fullPath,
  async () => {
    mode.value = route.path === "/dead-letters" ? "dead" : props.initialMode;
    detailController?.abort();
    detailLoading.value = false;
    selected.value = null;
    checked.value = [];
    filters.value = {
      status: String(route.query.status ?? ""),
      channel: String(route.query.channel ?? ""),
      provider: String(route.query.provider ?? ""),
      from_ms: String(route.query.from_ms ?? ""),
      to_ms: String(route.query.to_ms ?? ""),
      cursor: String(route.query.cursor ?? ""),
    };
    fromLocal.value = datetimeLocalFromMillis(filters.value.from_ms);
    toLocal.value = datetimeLocalFromMillis(filters.value.to_ms);
    previous.value = [];
    await load(true);
  },
);
</script>

<template>
  <section class="page-workspace deliveries-workspace">
    <header class="page-heading">
      <div>
        <p class="eyebrow">运行记录 / 投递</p>
        <h1>投递任务</h1>
        <p class="page-intro">跟踪外部通道的每次发送、重试与最终结果。</p>
      </div>
      <div class="mode-switch" aria-label="投递记录类型">
        <button
          :class="{ active: mode === 'all' }"
          :aria-pressed="mode === 'all'"
          @click="switchMode('all')"
        >
          全部
        </button>
        <button
          :class="{ active: mode === 'dead' }"
          :aria-pressed="mode === 'dead'"
          @click="switchMode('dead')"
        >
          死信
        </button>
      </div>
    </header>
    <form class="filter-bar" @submit.prevent="apply()">
      <label
        >状态<select v-model="filters.status">
          <option value="">全部状态</option>
          <option
            v-for="value in [
              'pending',
              'processing',
              'retry',
              'succeeded',
              'dead',
              'cancelled',
              'skipped',
            ]"
            :key="value"
          >
            {{ displayStatus(value) }}
          </option>
        </select></label
      ><label>通道 ID<input v-model="filters.channel" maxlength="128" /></label
      ><label
        >服务提供方<input v-model="filters.provider" maxlength="64" /></label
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
    <p v-if="detailError" class="form-error" role="alert">
      {{ detailError }}
    </p>
    <div v-if="mode === 'dead' && errorGroups.length" class="error-summary">
      <span v-for="[code, count] in errorGroups" :key="code"
        ><strong>{{ count }}</strong> {{ code }}</span
      >
    </div>
    <div v-if="mode === 'dead' && checked.length" class="heading-actions">
      <button class="secondary" :disabled="busy" @click="batch('replay')">
        重放所选
      </button>
      <button class="danger-command" :disabled="busy" @click="batch('cancel')">
        取消所选
      </button>
    </div>
    <div class="records-list delivery-list" role="table" :aria-busy="loading">
      <div
        :class="[
          'records-head',
          'delivery-records-head',
          { 'is-selectable': mode === 'dead' },
        ]"
        role="row"
      >
        <span v-if="mode === 'dead'" aria-hidden="true"></span>
        <span role="columnheader">通道与提供方</span
        ><span role="columnheader">状态</span
        ><span role="columnheader">最近结果</span
        ><span role="columnheader">关键时间</span
        ><span role="columnheader">消息 ID</span
        ><span role="columnheader">操作</span>
      </div>
      <div v-if="loading" class="skeleton-rows">
        <span class="sr-only">正在加载投递任务...</span>
        <div v-for="n in 5" :key="n" class="skeleton-row">
          <div class="skeleton-line skeleton-wide"></div>
          <div class="skeleton-line skeleton-badge"></div>
          <div class="skeleton-line skeleton-short"></div>
        </div>
      </div>
      <p v-else-if="!items.length" class="empty-list">暂无投递任务</p>
      <article
        v-for="item in items"
        :key="item.id"
        :class="[
          'delivery-row',
          'record-clickable',
          { 'is-selectable': mode === 'dead' },
        ]"
        role="row"
        tabindex="0"
        @click="inspect(item)"
        @keydown.enter="inspect(item)"
        @keydown.space.prevent="inspect(item)"
      >
        <input
          v-if="mode === 'dead'"
          type="checkbox"
          class="delivery-select"
          :checked="checked.includes(item.id)"
          :aria-label="`选择 ${item.id}`"
          @click.stop
          @keydown.stop
          @change="toggle(item.id, ($event.target as HTMLInputElement).checked)"
        />
        <div class="channel-main" data-label="通道" role="cell">
          <div>
            <strong>{{ item.channel_name }}</strong
            ><small
              >{{ item.provider_type }} · {{ item.kind }} ·
              {{ item.attempt_count }}/{{ item.max_attempts }}</small
            >
          </div>
        </div>
        <span
          :class="['token-status', 'channel-state', `status-${item.status}`]"
          data-label="状态"
          role="cell"
          >{{ displayStatus(item.status) }}</span
        >
        <div class="delivery-result" data-label="最近结果" role="cell">
          <div>
            <strong>{{ resultLabel(item) }}</strong>
            <small
              v-if="resultDetail(item)"
              :title="
                [item.last_error_code, item.last_error_message]
                  .filter(Boolean)
                  .join(' · ')
              "
              >{{ resultDetail(item) }}</small
            >
          </div>
        </div>
        <div class="delivery-time" data-label="关键时间" role="cell">
          <div>
            <small>{{ keyTime(item).label }}</small>
            <time>{{ formatDate(keyTime(item).value) }}</time>
          </div>
        </div>
        <code
          class="delivery-message-id"
          data-label="消息 ID"
          role="cell"
          :title="item.message_id"
          >{{ item.message_id }}</code
        >
        <div class="row-actions" role="cell" @click.stop @keydown.stop>
          <button
            v-if="item.status === 'retry'"
            class="secondary"
            :disabled="busy"
            @click="act(item, 'retry-now')"
          >
            立即重试
          </button>
          <button
            v-if="item.status === 'dead'"
            class="secondary"
            :disabled="busy"
            @click="act(item, 'replay')"
          >
            重放
          </button>
          <button
            v-if="
              ['pending', 'processing', 'retry', 'dead'].includes(item.status)
            "
            class="danger-command"
            :disabled="busy"
            @click="act(item, 'cancel')"
          >
            取消
          </button>
        </div>
      </article>
    </div>
    <div class="pagination">
      <button
        class="secondary"
        :disabled="!previous.length"
        @click="previousPage"
      >
        上一页</button
      ><button class="secondary" :disabled="!nextCursor" @click="nextPage">
        下一页
      </button>
    </div>
    <el-dialog
      v-model="detailVisible"
      class="delivery-detail-dialog"
      width="760px"
      align-center
      destroy-on-close
      :show-close="false"
    >
      <template #header>
        <header v-if="selected" class="dialog-heading">
          <div>
            <p class="eyebrow">投递详情</p>
            <h2>{{ selected.channel_name }}</h2>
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
            <dt>状态</dt>
            <dd>
              <span :class="['token-status', `status-${selected.status}`]">{{
                displayStatus(selected.status)
              }}</span>
            </dd>
          </div>
          <div>
            <dt>投递类型</dt>
            <dd>{{ selected.provider_type }} · {{ selected.kind }}</dd>
          </div>
          <div>
            <dt>尝试次数</dt>
            <dd>{{ selected.attempt_count }}/{{ selected.max_attempts }}</dd>
          </div>
          <div>
            <dt>消息 ID</dt>
            <dd>
              <code>{{ selected.message_id }}</code>
            </dd>
          </div>
          <div>
            <dt>重试策略</dt>
            <dd>
              <code>{{ selected.retry_policy_id }}</code>
            </dd>
          </div>
        </dl>
        <div
          v-if="selected.last_error_code || selected.last_error_message"
          class="delivery-error"
        >
          <strong>{{ selected.last_error_code || "投递失败" }}</strong>
          <p>{{ selected.last_error_message }}</p>
        </div>
        <h3>尝试记录</h3>
        <div class="records-list attempt-list" :aria-busy="detailLoading">
          <p
            v-if="detailLoading && !selected.attempts?.length"
            class="empty-list"
          >
            正在加载尝试记录...
          </p>
          <article
            v-for="attempt in selected.attempts"
            :key="attempt.id"
            class="attempt-row"
          >
            <div class="channel-main">
              <div>
                <strong
                  >第 {{ attempt.attempt_no }} 次尝试 ·
                  {{ displayStatus(attempt.outcome) }}</strong
                ><small
                  >{{ formatDate(attempt.started_at) }} ·
                  {{ attempt.duration_ms ?? 0 }}ms</small
                >
              </div>
            </div>
            <span class="channel-state"
              >HTTP {{ attempt.http_status ?? "-" }}</span
            >
            <small
              >{{ attempt.provider_code }} {{ attempt.error_message }}</small
            >
          </article>
          <p
            v-if="!detailLoading && !selected.attempts?.length"
            class="empty-list"
          >
            暂无尝试记录
          </p>
        </div>
      </section>
    </el-dialog>
  </section>
</template>
