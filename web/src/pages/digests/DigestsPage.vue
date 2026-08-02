<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from "vue";
import { digestAPI, type DigestBucket } from "../../digests/api";
import { displayStatus } from "../../utils/display";
import { confirmAction } from "../../utils/confirm";

defineEmits<{ close: [] }>();
const statuses = ["", "open", "processing", "error", "flushed"];
const status = ref(
  new globalThis.URLSearchParams(globalThis.location.search).get(
    "digest_status",
  ) ?? "",
);
if (!statuses.includes(status.value)) status.value = "";
const items = ref<DigestBucket[]>([]);
const selected = ref<DigestBucket | null>(null);
const busy = ref(false);
const error = ref("");
let timer = 0;

async function load() {
  error.value = "";
  try {
    items.value = (await digestAPI.list(status.value)).items;
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "无法加载摘要桶";
  }
}

async function filter() {
  const query = new globalThis.URLSearchParams(globalThis.location.search);
  if (status.value) query.set("digest_status", status.value);
  else query.delete("digest_status");
  globalThis.history.replaceState(
    null,
    "",
    `${globalThis.location.pathname}${query.size ? `?${query}` : ""}`,
  );
  selected.value = null;
  await load();
}

async function inspect(item: DigestBucket) {
  selected.value = await digestAPI.get(item.id);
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
  await load();
  timer = globalThis.setInterval(load, 1000);
});
onBeforeUnmount(() => globalThis.clearInterval(timer));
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
    <label class="digest-filter"
      >状态
      <select v-model="status" @change="filter">
        <option value="">全部</option>
        <option value="open">开放</option>
        <option value="processing">处理中</option>
        <option value="error">错误</option>
        <option value="flushed">已输出</option>
      </select>
    </label>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    <div class="records-list digest-list">
      <div class="records-head digest-records-head" aria-hidden="true">
        <span>聚合键与窗口</span><span>状态与计数</span><span>操作</span>
      </div>
      <p v-if="!items.length" class="empty-list">暂无摘要桶</p>
      <article v-for="item in items" :key="item.id" class="digest-row">
        <div class="channel-main">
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
          >{{ displayStatus(item.status) }} · {{ item.item_count }} /
          {{ item.stored_count }} / {{ item.dropped_count }}</span
        >
        <div class="row-actions">
          <button class="secondary" @click="inspect(item)">详情</button>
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
    <section v-if="selected" class="digest-detail">
      <header class="digest-detail-heading">
        <div>
          <h2>{{ selected.aggregation_key }}</h2>
          <p v-if="selected.last_error" class="delivery-error">
            {{ selected.last_error }}
          </p>
        </div>
        <button class="secondary" @click="selected = null">关闭</button>
      </header>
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
      <ol class="digest-samples">
        <li v-for="sample in selected.items" :key="sample.id">
          <strong>{{ sample.title || "(无标题)" }}</strong>
          <p>{{ sample.content }}</p>
        </li>
      </ol>
    </section>
  </section>
</template>
