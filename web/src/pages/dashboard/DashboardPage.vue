<script setup lang="ts">
import { defineAsyncComponent, onBeforeUnmount, onMounted, ref } from "vue";
import {
  managementAPI,
  type DashboardData,
  type RuntimeDashboardData,
  type RuntimeRange,
} from "../../api/management";
import { useEventInvalidation } from "../../api/events";
import { formatBytes, formatDate } from "../../utils/date";
import { displayStatus } from "../../utils/display";
import DigestDashboard from "./DigestDashboard.vue";

const RuntimeHistoryChart = defineAsyncComponent(
  () => import("./RuntimeHistoryChart.vue"),
);

const data = ref<DashboardData>();
const loading = ref(true);
const error = ref("");
const runtimeData = ref<RuntimeDashboardData>();
const runtimeError = ref("");
const runtimeRange = ref<RuntimeRange>("1h");
const ranges: Array<{ value: RuntimeRange; label: string }> = [
  { value: "1h", label: "1 小时" },
  { value: "6h", label: "6 小时" },
  { value: "24h", label: "24 小时" },
  { value: "7d", label: "7 天" },
];
let runtimeTimer: number | undefined;
let mounted = false;
let runtimeRequest = 0;
let runtimeController: globalThis.AbortController | undefined;
let dashboardController: globalThis.AbortController | undefined;
async function load() {
  dashboardController?.abort();
  const controller = new globalThis.AbortController();
  dashboardController = controller;
  try {
    data.value = await managementAPI.dashboard(controller.signal);
    error.value = "";
  } catch (reason) {
    if (controller.signal.aborted) return;
    error.value = reason instanceof Error ? reason.message : "无法加载概览数据";
  } finally {
    if (dashboardController === controller) dashboardController = undefined;
    loading.value = false;
  }
}
function scheduleRuntime() {
  globalThis.clearTimeout(runtimeTimer);
  if (!mounted || globalThis.document?.hidden) return;
  const seconds = runtimeData.value?.sample_interval_seconds ?? 15;
  runtimeTimer = globalThis.setTimeout(
    () => void loadRuntime(),
    Math.max(5, seconds) * 1000,
  );
}
async function loadRuntime() {
  globalThis.clearTimeout(runtimeTimer);
  runtimeController?.abort();
  const controller = new globalThis.AbortController();
  runtimeController = controller;
  const request = ++runtimeRequest;
  try {
    const result = await managementAPI.runtimeDashboard(
      runtimeRange.value,
      controller.signal,
    );
    if (request !== runtimeRequest || controller.signal.aborted) return;
    runtimeData.value = result;
    runtimeError.value = "";
  } catch (reason) {
    if (request !== runtimeRequest || controller.signal.aborted) return;
    runtimeError.value =
      reason instanceof Error ? reason.message : "无法加载运行指标";
  } finally {
    if (runtimeController === controller) runtimeController = undefined;
    if (mounted && request === runtimeRequest) {
      scheduleRuntime();
    }
  }
}
function handleVisibilityChange() {
  if (globalThis.document?.hidden) {
    globalThis.clearTimeout(runtimeTimer);
  } else if (mounted) {
    void loadRuntime();
  }
}
function selectRuntimeRange(value: RuntimeRange) {
  if (runtimeRange.value === value) return;
  runtimeRange.value = value;
  void loadRuntime();
}
onMounted(() => {
  mounted = true;
  globalThis.document?.addEventListener(
    "visibilitychange",
    handleVisibilityChange,
  );
  load();
  loadRuntime();
});
onBeforeUnmount(() => {
  mounted = false;
  globalThis.document?.removeEventListener(
    "visibilitychange",
    handleVisibilityChange,
  );
  globalThis.clearTimeout(runtimeTimer);
  runtimeController?.abort();
  dashboardController?.abort();
});
const connected = useEventInvalidation(load, { refreshOnInitialOpen: false });
</script>
<template>
  <section class="page-workspace">
    <header class="page-heading">
      <div>
        <p class="eyebrow">交换台 / 实时状态</p>
        <h1>消息流概览</h1>
        <p class="page-intro">从接入、排队到外部投递，检查当前消息链路。</p>
      </div>
      <span :class="['live-state', { connected }]">{{
        connected ? "实时提示已连接" : "实时提示重连中"
      }}</span>
    </header>
    <p v-if="error" class="form-error">{{ error }}</p>
    <p v-if="data?.storage_protected" class="form-error" role="alert">
      存储保护已启用：{{ data.storage_protection_reason }}
    </p>
    <div v-if="loading" class="skeleton-dashboard" aria-busy="true">
      <span class="sr-only">正在加载...</span>
      <div class="skeleton-metric-band">
        <div v-for="n in 7" :key="n" class="skeleton-metric-cell">
          <div class="skeleton-line skeleton-short"></div>
          <div class="skeleton-line skeleton-value"></div>
        </div>
      </div>
      <div class="skeleton-chart-card">
        <div class="skeleton-line skeleton-title"></div>
        <div class="skeleton-chart-area"></div>
      </div>
    </div>
    <template v-else-if="data">
      <div class="dashboard-metrics">
        <div
          class="metric-band metric-band-traffic"
          aria-label="消息链路核心指标"
        >
          <div class="metric-primary metric-ingest">
            <span>1 小时接入</span><strong>{{ data.ingest["1h"] }}</strong>
            <small>条消息进入中继</small>
          </div>
          <div class="metric-primary">
            <span>24 小时接入</span><strong>{{ data.ingest["24h"] }}</strong>
            <small>过去一天累计</small>
          </div>
          <div :class="['metric-pending', { 'is-alert': data.pending > 0 }]">
            <span>队列积压</span><strong>{{ data.pending }}</strong
            ><small>{{ formatDate(data.oldest_pending_at) }}</small>
          </div>
        </div>
        <div class="metric-band metric-band-system" aria-label="系统运行资源">
          <div>
            <span>数据库 / WAL</span
            ><strong>{{ formatBytes(data.database_bytes) }}</strong
            ><small>{{ formatBytes(data.wal_bytes) }} WAL</small>
          </div>
          <div>
            <span>磁盘可用</span
            ><strong>{{ formatBytes(data.disk_free_bytes) }}</strong>
          </div>
          <div>
            <span>CPU 占用</span
            ><strong v-if="runtimeData?.current"
              >{{ runtimeData.current.cpu_percent.toFixed(1) }}%</strong
            ><strong v-else>--</strong>
          </div>
          <div>
            <span>内存占用</span
            ><strong v-if="runtimeData?.current">{{
              formatBytes(runtimeData.current.memory_rss_bytes)
            }}</strong
            ><strong v-else>--</strong
            ><small v-if="runtimeData?.current"
              >Go 堆
              {{ formatBytes(runtimeData.current.memory_heap_bytes) }}</small
            >
          </div>
        </div>
      </div>
      <section class="runtime-chart-section control-section">
        <header>
          <div>
            <p class="section-kicker">运行时</p>
            <h2>内存与 GC 历史</h2>
            <small v-if="runtimeData?.current">
              最近采样 {{ formatDate(runtimeData.current.sampled_at) }}
            </small>
          </div>
          <div class="range-control" aria-label="运行历史范围">
            <button
              v-for="range in ranges"
              :key="range.value"
              type="button"
              :class="{ active: runtimeRange === range.value }"
              :aria-pressed="runtimeRange === range.value"
              @click="selectRuntimeRange(range.value)"
            >
              {{ range.label }}
            </button>
          </div>
        </header>
        <p v-if="runtimeError" class="form-error" role="alert">
          {{ runtimeError }}
        </p>
        <RuntimeHistoryChart :samples="runtimeData?.samples ?? []" />
      </section>
      <DigestDashboard />
      <div class="dashboard-grid">
        <section class="status-panel">
          <header>
            <span class="panel-index">D</span>
            <h2>投递状态</h2>
          </header>
          <dl class="compact-stats">
            <div v-for="(count, status) in data.deliveries" :key="status">
              <dt>{{ displayStatus(String(status)) }}</dt>
              <dd>{{ count }}</dd>
            </div>
            <div
              v-if="!Object.keys(data.deliveries).length"
              class="status-empty"
            >
              <dt>暂无投递</dt>
            </div>
          </dl>
        </section>
        <section class="status-panel">
          <header>
            <span class="panel-index">C</span>
            <h2>通道状态</h2>
          </header>
          <div class="data-list">
            <div
              v-for="channel in data.channels"
              :key="String(channel.id)"
              class="data-row"
            >
              <strong>{{ channel.name }}</strong
              ><span>{{ channel.provider_type }}</span
              ><span>{{ displayStatus(String(channel.health_status)) }}</span>
            </div>
            <p v-if="!data.channels.length" class="empty-list">暂无通道</p>
          </div>
        </section>
      </div></template
    >
  </section>
</template>
