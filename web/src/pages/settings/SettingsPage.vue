<script setup lang="ts">
import { onMounted, ref } from "vue";
import { managementAPI, type SettingsData } from "../../api/management";
const model = ref<SettingsData>(),
  loading = ref(true),
  busy = ref(false),
  error = ref(""),
  notice = ref("");
async function load() {
  try {
    model.value = await managementAPI.settings();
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
      ? "设置已保存，需要重启"
      : "设置已保存";
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "设置校验失败";
  } finally {
    busy.value = false;
  }
}
onMounted(load);
</script>
<template>
  <section class="page-workspace">
    <header class="page-heading">
      <div>
        <p class="eyebrow">SYSTEM</p>
        <h1>Settings</h1>
      </div>
    </header>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    <p v-if="notice" class="validation-success">{{ notice }}</p>
    <div v-if="loading" class="empty-list">正在加载...</div>
    <form v-else-if="model" class="settings-form" @submit.prevent="save">
      <section>
        <h2>数据与队列</h2>
        <div class="field-grid">
          <label
            >保留天数<input
              v-model.number="model.retention_days"
              type="number"
              min="1"
              max="3650" /></label
          ><label
            >积压告警阈值<input
              v-model.number="model.backlog_warning_threshold"
              type="number"
              min="100"
              max="10000000"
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
              placeholder="Asia/Shanghai" /></label
          ><label class="check-row"
            ><input
              v-model="model.allow_private_webhook_targets"
              type="checkbox"
            />允许受控私网 Webhook</label
          ><label class="full-field"
            >出站代理 URL
            <input
              v-model="model.outbound_proxy_url"
              type="password"
              autocomplete="off"
              placeholder="留空不配置；保存后不回显"
            /><small>{{
              model.outbound_proxy_configured
                ? "已配置代理，值不会回显"
                : "未配置代理"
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
  </section>
</template>
