<script setup lang="ts">
import { onMounted, ref } from "vue";
import { DatabaseBackup, Gauge, ScanSearch } from "lucide-vue-next";
import {
  managementAPI,
  type BackupItem,
  type SettingsData,
} from "../../api/management";
import { formatBytes, formatDate } from "../../utils/date";
import { confirmAction } from "../../utils/confirm";

const model = ref<SettingsData>();
const backups = ref<BackupItem[]>([]);
const loading = ref(true);
const busy = ref(false);
const operationBusy = ref("");
const password = ref("");
const error = ref("");
const notice = ref("");

async function load() {
  try {
    [model.value, backups.value] = await Promise.all([
      managementAPI.settings(),
      managementAPI.backups().then((value) => value.items),
    ]);
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "无法加载设置";
  } finally {
    loading.value = false;
  }
}
async function save() {
  if (!model.value) return;
  busy.value = true;
  error.value = "";
  try {
    model.value = await managementAPI.updateSettings(model.value);
    notice.value = model.value.restart_required.length
      ? "设置已保存，部分设置需要重启"
      : "设置已保存";
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "设置校验失败";
  } finally {
    busy.value = false;
  }
}
async function operate(action: "checkpoint" | "integrity-check" | "backup") {
  if (!password.value) {
    error.value = "请输入管理员密码";
    return;
  }
  if (
    !(await confirmAction("确认执行此维护操作？", {
      title: "执行维护操作",
      confirmButtonText: "执行",
      type: "warning",
    }))
  )
    return;
  operationBusy.value = action;
  error.value = "";
  try {
    const grant = await managementAPI.reauth(password.value);
    password.value = "";
    if (action === "backup") {
      const item = await managementAPI.createBackup(grant.token);
      notice.value = `备份已创建：${item.name}`;
      backups.value = (await managementAPI.backups()).items;
    } else {
      const result = await managementAPI.maintenance(action, grant.token);
      notice.value =
        action === "checkpoint"
          ? `检查点完成，写入 ${String(result.checkpointed_frames ?? 0)} 帧`
          : `完整性检查：${String(result.result ?? "ok")}`;
    }
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "维护操作失败";
  } finally {
    operationBusy.value = "";
  }
}
onMounted(load);
</script>

<template>
  <section class="page-workspace">
    <header class="page-heading">
      <div>
        <p class="eyebrow">系统管理</p>
        <h1>系统设置</h1>
      </div>
    </header>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    <p v-if="notice" class="success-note" role="status">{{ notice }}</p>
    <div v-if="loading" class="empty-list">正在加载...</div>
    <form v-else-if="model" class="settings-form" @submit.prevent="save">
      <section>
        <h2>保留策略</h2>
        <div class="field-grid">
          <label
            >成功/取消天数<input
              v-model.number="model.completed_days"
              type="number"
              min="1"
              max="3650"
          /></label>
          <label
            >死信天数<input
              v-model.number="model.dead_days"
              type="number"
              min="1"
              max="3650"
          /></label>
          <label
            >审计天数<input
              v-model.number="model.audit_days"
              type="number"
              min="1"
              max="3650"
          /></label>
          <label
            >运行指标采样秒数<input
              v-model.number="model.runtime_sample_interval_seconds"
              type="number"
              min="5"
              max="300"
          /></label>
          <label
            >运行指标保留小时<input
              v-model.number="model.runtime_history_retention_hours"
              type="number"
              min="1"
              max="720"
          /></label>
        </div>
      </section>
      <section>
        <h2>队列与存储</h2>
        <div class="field-grid">
          <label
            >最大待处理投递<input
              v-model.number="model.max_pending_deliveries"
              type="number"
              min="100"
              max="10000000"
          /></label>
          <label
            >最大开放摘要桶<input
              v-model.number="model.max_open_digest_buckets"
              type="number"
              min="1"
              max="1000000"
          /></label>
          <label
            >最大数据库字节<input
              v-model.number="model.max_database_bytes"
              type="number"
              min="1048576"
          /></label>
          <label
            >最小磁盘可用字节<input
              v-model.number="model.min_free_disk_bytes"
              type="number"
              min="1048576"
          /></label>
          <label
            >最小磁盘可用百分比<input
              v-model.number="model.min_free_disk_percent"
              type="number"
              min="1"
              max="100"
          /></label>
        </div>
      </section>
      <section>
        <h2>运行环境</h2>
        <div class="field-grid">
          <label
            >默认时区<input
              v-model="model.timezone"
              required
              placeholder="Asia/Shanghai"
          /></label>
          <label class="check-row"
            ><input
              v-model="model.allow_private_webhook_targets"
              type="checkbox"
            />允许受控私网回调</label
          >
          <label class="check-row"
            ><input
              v-model="model.allow_generic_webhook_via_proxy"
              type="checkbox"
            />通用回调使用代理</label
          >
          <label class="full-field"
            >出站代理 URL<input
              v-model="model.outbound_proxy_url"
              type="password"
              autocomplete="off"
              placeholder="保存后不回显"
            /><small>{{
              model.outbound_proxy_configured ? "已配置代理" : "未配置代理"
            }}</small></label
          >
          <label
            v-if="model.outbound_proxy_configured"
            class="check-row full-field"
            ><input
              v-model="model.clear_outbound_proxy"
              type="checkbox"
            />清除已保存的出站代理</label
          >
        </div>
      </section>
      <aside v-if="model.restart_required.length" class="restart-note">
        <strong>需要重启</strong
        ><span v-for="item in model.restart_required" :key="item">{{
          item
        }}</span>
      </aside>
      <div class="form-actions">
        <button class="primary" :disabled="busy">
          {{ busy ? "保存中..." : "保存设置" }}
        </button>
      </div>
    </form>
    <section v-if="!loading" class="settings-form maintenance-panel">
      <h2>维护与备份</h2>
      <label class="full-field"
        >管理员密码<input
          v-model="password"
          type="password"
          autocomplete="current-password"
      /></label>
      <div class="form-actions maintenance-actions">
        <button
          type="button"
          class="secondary"
          :disabled="!!operationBusy"
          @click="operate('checkpoint')"
        >
          <Gauge :size="17" /> 执行检查点
        </button>
        <button
          type="button"
          class="secondary"
          :disabled="!!operationBusy"
          @click="operate('integrity-check')"
        >
          <ScanSearch :size="17" /> 完整性检查
        </button>
        <button
          type="button"
          class="primary"
          :disabled="!!operationBusy"
          @click="operate('backup')"
        >
          <DatabaseBackup :size="17" /> 创建备份
        </button>
      </div>
      <div class="data-list">
        <div v-for="item in backups" :key="item.name" class="data-row">
          <strong>{{ item.name }}</strong
          ><span>{{ formatBytes(item.size_bytes) }}</span
          ><span>{{ formatDate(item.created_at) }}</span>
        </div>
        <p v-if="!backups.length" class="empty-list">暂无备份</p>
      </div>
    </section>
  </section>
</template>
