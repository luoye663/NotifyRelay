<script setup lang="ts">
import { onMounted, ref } from "vue";
import { managementAPI, type DashboardData } from "../../api/management";
import { useEventInvalidation } from "../../api/events";
import { formatBytes, formatDate } from "../../utils/date";
import { displayStatus } from "../../utils/display";
import DigestDashboard from "./DigestDashboard.vue";

const data = ref<DashboardData>();
const loading = ref(true);
const error = ref("");
async function load() {
  try {
    data.value = await managementAPI.dashboard();
    error.value = "";
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "无法加载概览数据";
  } finally {
    loading.value = false;
  }
}
onMounted(load);
const connected = useEventInvalidation(load);
</script>
<template>
  <section class="page-workspace">
    <header class="page-heading">
      <div>
        <p class="eyebrow">运行概览</p>
        <h1>概览</h1>
      </div>
      <span :class="['live-state', { connected }]">{{
        connected ? "实时提示已连接" : "实时提示重连中"
      }}</span>
    </header>
    <p v-if="error" class="form-error">{{ error }}</p>
    <p v-if="data?.storage_protected" class="form-error" role="alert">
      存储保护已启用：{{ data.storage_protection_reason }}
    </p>
    <div v-if="loading" class="empty-list">正在加载...</div>
    <template v-else-if="data"
      ><div class="metric-band">
        <div>
          <span>1 小时接入</span><strong>{{ data.ingest["1h"] }}</strong>
        </div>
        <div>
          <span>24 小时接入</span><strong>{{ data.ingest["24h"] }}</strong>
        </div>
        <div>
          <span>队列积压</span><strong>{{ data.pending }}</strong
          ><small>{{ formatDate(data.oldest_pending_at) }}</small>
        </div>
        <div>
          <span>数据库 / WAL</span
          ><strong>{{ formatBytes(data.database_bytes) }}</strong
          ><small>{{ formatBytes(data.wal_bytes) }} WAL</small>
        </div>
        <div>
          <span>磁盘可用</span
          ><strong>{{ formatBytes(data.disk_free_bytes) }}</strong>
        </div>
      </div>
      <DigestDashboard />
      <div class="dashboard-grid">
        <section>
          <h2>投递状态</h2>
          <dl class="compact-stats">
            <div v-for="(count, status) in data.deliveries" :key="status">
              <dt>{{ displayStatus(String(status)) }}</dt>
              <dd>{{ count }}</dd>
            </div>
          </dl>
        </section>
        <section>
          <h2>通道状态</h2>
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
