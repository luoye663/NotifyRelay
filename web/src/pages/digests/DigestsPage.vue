<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { X } from "lucide-vue-next";
import { useRoute, useRouter } from "vue-router";
import { digestAPI, type DigestBucket } from "../../digests/api";
import { displayStatus } from "../../utils/display";
import { confirmAction } from "../../utils/confirm";

defineEmits<{ close: [] }>();
const statuses = ["", "open", "processing", "error", "flushed"];
const route = useRoute();
const router = useRouter();
const status = ref(String(route.query.digest_status ?? ""));
if (!statuses.includes(status.value)) status.value = "";
const items = ref<DigestBucket[]>([]);
const selected = ref<DigestBucket | null>(null);
const busy = ref(false);
const loading = ref(true);
const detailLoading = ref(false);
const error = ref("");
const detailError = ref("");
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
let timer = 0;
let mounted = false;
let listController: globalThis.AbortController | undefined;
let detailController: globalThis.AbortController | undefined;

async function load() {
  listController?.abort();
  const controller = new globalThis.AbortController();
  listController = controller;
  try {
    const result = await digestAPI.list(status.value, controller.signal);
    if (controller.signal.aborted) return;
    items.value = result.items;
    error.value = "";
  } catch (reason) {
    if (controller.signal.aborted) return;
    error.value = reason instanceof Error ? reason.message : "无法加载摘要桶";
  } finally {
    if (listController === controller) listController = undefined;
    loading.value = false;
  }
}

function schedulePoll() {
  globalThis.clearTimeout(timer);
  if (!mounted || globalThis.document?.hidden) return;
  timer = globalThis.setTimeout(async () => {
    if (!mounted || globalThis.document?.hidden) return;
    await load();
    schedulePoll();
  }, 3000);
}

function handleVisibilityChange() {
  if (globalThis.document?.hidden) {
    globalThis.clearTimeout(timer);
  } else if (mounted) {
    void load().then(schedulePoll);
  }
}

async function filter() {
  const query = { ...route.query };
  delete query.digest_status;
  await router.replace({
    query: status.value ? { ...query, digest_status: status.value } : query,
  });
  selected.value = null;
  await load();
}

async function clearFilter() {
  status.value = "";
  await filter();
}

async function inspect(item: DigestBucket) {
  detailController?.abort();
  const controller = new globalThis.AbortController();
  detailController = controller;
  detailError.value = "";
  selected.value = item;
  detailLoading.value = true;
  try {
    const detail = await digestAPI.get(item.id, controller.signal);
    if (controller.signal.aborted) return;
    selected.value = detail;
  } catch (reason) {
    if (controller.signal.aborted) return;
    detailError.value =
      reason instanceof Error ? reason.message : "无法加载摘要桶详情";
  } finally {
    if (detailController === controller) {
      detailController = undefined;
      detailLoading.value = false;
    }
  }
}

async function act(item: DigestBucket, action: "close" | "retry") {
  if (
    action === "close" &&
    !(await confirmAction("确认立即关闭此摘要桶？", {
      title: "关闭摘要桶",
      confirmButtonText: "立即关闭",
      type: "warning",
    }))
  )
    return;
  busy.value = true;
  error.value = "";
  try {
    await digestAPI.action(item.id, action);
    selected.value = null;
    await load();
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "摘要操作失败";
  } finally {
    busy.value = false;
  }
}

onMounted(async () => {
  mounted = true;
  globalThis.document?.addEventListener(
    "visibilitychange",
    handleVisibilityChange,
  );
  await load();
  schedulePoll();
});
onBeforeUnmount(() => {
  mounted = false;
  globalThis.document?.removeEventListener(
    "visibilitychange",
    handleVisibilityChange,
  );
  globalThis.clearTimeout(timer);
  listController?.abort();
  detailController?.abort();
});
</script>

<template>
  <section class="page-workspace digest-workspace">
    <header class="page-heading">
      <div>
        <p class="eyebrow">运行记录 / 摘要</p>
        <h1>摘要桶</h1>
        <p class="page-intro">查看聚合窗口、压缩结果和被省略的消息数量。</p>
      </div>
    </header>
    <form class="filter-bar digest-filter" @submit.prevent="filter">
      <label
        >状态
        <select v-model="status" @change="filter">
          <option value="">全部</option>
          <option value="open">开放</option>
          <option value="processing">处理中</option>
          <option value="error">错误</option>
          <option value="flushed">已输出</option>
        </select>
      </label>
      <button
        v-if="status"
        type="button"
        class="secondary"
        @click="clearFilter"
      >
        清除筛选
      </button>
    </form>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    <p v-if="detailError" class="form-error" role="alert">
      {{ detailError }}
    </p>
    <div class="records-list digest-list" role="table" :aria-busy="loading">
      <div class="records-head digest-records-head" role="row">
        <span role="columnheader">聚合键与窗口</span
        ><span role="columnheader">状态与计数</span
        ><span role="columnheader">操作</span>
      </div>
      <div v-if="loading" class="skeleton-rows">
        <span class="sr-only">正在加载摘要桶...</span>
        <div v-for="n in 4" :key="n" class="skeleton-row">
          <div class="skeleton-line skeleton-wide"></div>
          <div class="skeleton-line skeleton-short"></div>
        </div>
      </div>
      <p v-else-if="!items.length" class="empty-list">暂无摘要桶</p>
      <article
        v-for="item in items"
        :key="item.id"
        class="digest-row record-clickable"
        role="row"
        tabindex="0"
        @click="inspect(item)"
        @keydown.enter="inspect(item)"
        @keydown.space.prevent="inspect(item)"
      >
        <div class="channel-main" role="cell">
          <span :class="['status-dot', item.status]"></span>
          <div>
            <strong>{{ item.aggregation_key }}</strong>
            <small
              >{{ item.channel_name }} ·
              {{ new Date(item.window_start).toLocaleString() }} -
              {{ new Date(item.window_end).toLocaleString() }}</small
            >
          </div>
        </div>
        <span
          :class="['channel-state', `status-${item.status}`]"
          data-label="状态与计数"
          role="cell"
          >{{ displayStatus(item.status) }} · {{ item.item_count }} /
          {{ item.stored_count }} / {{ item.dropped_count }}</span
        >
        <div class="row-actions" role="cell" @click.stop @keydown.stop>
          <button
            v-if="item.status === 'open'"
            class="danger-command"
            :disabled="busy"
            @click="act(item, 'close')"
          >
            立即关闭
          </button>
          <button
            v-if="item.status === 'error'"
            class="secondary"
            :disabled="busy"
            @click="act(item, 'retry')"
          >
            重试
          </button>
        </div>
      </article>
    </div>
    <el-dialog
      v-model="detailVisible"
      class="digest-detail-dialog"
      width="760px"
      align-center
      destroy-on-close
      :show-close="false"
    >
      <template #header>
        <header v-if="selected" class="dialog-heading">
          <div>
            <p class="eyebrow">摘要详情</p>
            <h2>{{ selected.aggregation_key }}</h2>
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
        <p v-if="selected.last_error" class="delivery-error">
          {{ selected.last_error }}
        </p>
        <dl class="digest-counts">
          <div>
            <dt>总数</dt>
            <dd>{{ selected.item_count }}</dd>
          </div>
          <div>
            <dt>样本</dt>
            <dd>{{ selected.stored_count }}</dd>
          </div>
          <div>
            <dt>省略</dt>
            <dd>{{ selected.dropped_count }}</dd>
          </div>
        </dl>
        <p v-if="selected.output_delivery_id">
          <strong>输出投递：</strong>{{ selected.output_delivery_id }}
        </p>
        <p v-if="detailLoading && !selected.items?.length" class="empty-list">
          正在加载样本消息...
        </p>
        <ol v-else class="digest-samples">
          <li v-for="sample in selected.items" :key="sample.id">
            <strong>{{ sample.title || "(无标题)" }}</strong>
            <p>{{ sample.content }}</p>
          </li>
        </ol>
      </section>
    </el-dialog>
  </section>
</template>
