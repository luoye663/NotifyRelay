<script setup lang="ts">
import { onMounted, ref } from "vue";
import { DatabaseBackup, Gauge, ScanSearch, X } from "lucide-vue-next";
import {
  managementAPI,
  type BackupItem,
  type SettingsData,
} from "../../api/management";
import { formatBytes, formatDate } from "../../utils/date";
import SecretInput from "../../components/SecretInput.vue";
const model = ref<SettingsData>();
const backups = ref<BackupItem[]>([]);
const loading = ref(true);
const busy = ref(false);
const operationBusy = ref("");
const password = ref("");
const operationDialogOpen = ref(false);
const pendingOperation = ref<"checkpoint" | "integrity-check" | "backup">();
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
    notice.value = "设置已保存";
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "设置校验失败";
  } finally {
    busy.value = false;
  }
}
const operationLabels = {
  checkpoint: "执行检查点",
  "integrity-check": "运行完整性检查",
  backup: "创建备份",
} as const;
function requestOperation(action: "checkpoint" | "integrity-check" | "backup") {
  pendingOperation.value = action;
  password.value = "";
  operationDialogOpen.value = true;
}
async function operate() {
  const action = pendingOperation.value;
  if (!action) return;
  if (!password.value) {
    error.value = "请输入管理员密码";
    return;
  }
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
    operationDialogOpen.value = false;
    pendingOperation.value = undefined;
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "维护操作失败";
  } finally {
    operationBusy.value = "";
  }
}
onMounted(load);
</script>

<template>
  <section class="page-workspace settings-workspace">
    <header class="page-heading">
      <div>
        <p class="eyebrow">系统管理</p>
        <h1>系统设置</h1>
      </div>
    </header>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    <p v-if="notice" class="success-note" role="status">{{ notice }}</p>
    <div v-if="loading" class="empty-list">正在加载...</div>
    <div v-else-if="model" class="settings-layout">
      <aside class="settings-index" aria-label="设置分区">
        <strong>设置分区</strong>
        <nav>
          <a href="#retention-settings">保留策略</a>
          <a href="#capacity-settings">队列与存储</a>
          <a href="#runtime-settings">运行环境</a>
          <a href="#login-security-settings">登录安全</a>
          <a href="#maintenance-settings">维护与备份</a>
        </nav>
      </aside>
      <main class="settings-content">
        <div class="settings-scroll-area">
          <form
            id="system-settings-form"
            class="settings-form"
            @submit.prevent="save"
          >
            <section id="retention-settings">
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
            <section id="login-security-settings">
              <h2>登录安全</h2>
              <div class="field-grid">
                <label class="check-row full-field"
                  ><input
                    v-model="model.turnstile_enabled"
                    type="checkbox"
                  />登录时启用 Cloudflare Turnstile</label
                >
                <label class="full-field"
                  >Site Key<input
                    v-model.trim="model.turnstile_site_key"
                    maxlength="256"
                    autocomplete="off"
                    placeholder="0x4AAAA..."
                /></label>
                <label class="full-field"
                  >Secret Key<SecretInput
                    v-model="model.turnstile_secret_key"
                    maxlength="256"
                    placeholder="留空以保留当前密钥"
                  /><small>{{
                    model.turnstile_secret_configured
                      ? "已配置 Secret Key"
                      : "未配置 Secret Key"
                  }}</small></label
                >
                <label
                  v-if="model.turnstile_secret_configured"
                  class="check-row full-field"
                  ><input
                    v-model="model.turnstile_clear_secret"
                    type="checkbox"
                  />保存时清除 Secret Key</label
                >
              </div>
            </section>
            <section id="capacity-settings">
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
            <section id="runtime-settings">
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
                    v-model="model.use_outbound_proxy"
                    type="checkbox"
                  />使用代理</label
                >
                <label class="full-field"
                  >出站代理 URL<input
                    v-model="model.outbound_proxy_url"
                    type="url"
                    autocomplete="off"
                    placeholder="http://proxy.example:8080"
                  /><small>{{
                    model.outbound_proxy_configured
                      ? "已配置代理"
                      : "未配置代理"
                  }}</small></label
                >
              </div>
            </section>
          </form>
          <section
            id="maintenance-settings"
            class="settings-form maintenance-panel"
          >
            <h2>维护与备份</h2>
            <div class="form-actions maintenance-actions">
              <button
                type="button"
                class="secondary"
                :disabled="!!operationBusy"
                @click="requestOperation('checkpoint')"
              >
                <Gauge :size="17" /> 执行检查点
              </button>
              <button
                type="button"
                class="secondary"
                :disabled="!!operationBusy"
                @click="requestOperation('integrity-check')"
              >
                <ScanSearch :size="17" /> 完整性检查
              </button>
              <button
                type="button"
                class="primary"
                :disabled="!!operationBusy"
                @click="requestOperation('backup')"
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
        </div>
        <div class="settings-save-bar">
          <div class="settings-save-inner">
            <button
              class="primary"
              type="submit"
              form="system-settings-form"
              :disabled="busy"
            >
              {{ busy ? "保存中..." : "保存设置" }}
            </button>
          </div>
        </div>
      </main>
    </div>
    <el-dialog
      v-model="operationDialogOpen"
      class="maintenance-dialog"
      width="480px"
      align-center
      destroy-on-close
      :show-close="false"
    >
      <template #header>
        <header class="dialog-heading">
          <div>
            <p class="eyebrow">安全确认</p>
            <h2>
              {{
                pendingOperation
                  ? operationLabels[pendingOperation]
                  : "维护操作"
              }}
            </h2>
          </div>
          <button
            type="button"
            class="icon-button"
            title="关闭"
            aria-label="关闭"
            @click="operationDialogOpen = false"
          >
            <X />
          </button>
        </header>
      </template>
      <form class="maintenance-confirm" @submit.prevent="operate">
        <p>此操作会访问或修改实例存储，请重新验证管理员身份。</p>
        <label
          >管理员密码<input
            v-model="password"
            type="password"
            autocomplete="current-password"
            required
        /></label>
        <footer class="dialog-actions">
          <button
            type="button"
            class="secondary"
            @click="operationDialogOpen = false"
          >
            取消
          </button>
          <button class="primary" :disabled="!!operationBusy || !password">
            {{ operationBusy ? "执行中..." : "确认执行" }}
          </button>
        </footer>
      </form>
    </el-dialog>
  </section>
</template>
