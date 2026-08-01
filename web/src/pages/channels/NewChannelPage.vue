<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import DynamicForm from "../../components/DynamicForm.vue";
import {
  channelAction,
  createChannel,
  listChannels,
  updateChannel,
  type Channel,
} from "../../channels/api";
import { listProviderTypes } from "../../providers/api";
import type { ProviderDefinition } from "../../providers/types";

const emit = defineEmits<{ close: [] }>();
const providers = ref<ProviderDefinition[]>([]);
const channels = ref<Channel[]>([]);
const selectedType = ref("");
const config = ref<Record<string, unknown>>({});
const name = ref("");
const editing = ref<Channel | null>(null);
const clearSecretKeys = ref<string[]>([]);
const mode = ref<"list" | "form">("list");
const loading = ref(true);
const busy = ref(false);
const error = ref("");
const notice = ref("");
const form = ref<InstanceType<typeof DynamicForm>>();
const selected = computed(() =>
  providers.value.find((item) => item.type === selectedType.value),
);
const setSecrets = computed(() =>
  Object.fromEntries(
    Object.entries(editing.value?.secrets ?? {}).map(([key, value]) => [
      key,
      value.is_set,
    ]),
  ),
);

onMounted(load);
async function load() {
  loading.value = true;
  error.value = "";
  try {
    [providers.value, channels.value] = await Promise.all([
      listProviderTypes(),
      listChannels(),
    ]);
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "无法加载通道";
  } finally {
    loading.value = false;
  }
}
function create() {
  editing.value = null;
  selectedType.value = "";
  name.value = "";
  config.value = {};
  clearSecretKeys.value = [];
  error.value = "";
  mode.value = "form";
}
function edit(item: Channel) {
  editing.value = item;
  selectedType.value = item.provider_type;
  name.value = item.name;
  config.value = { ...item.config };
  clearSecretKeys.value = [];
  error.value = "";
  mode.value = "form";
}
function selectProvider() {
  config.value = {};
  clearSecretKeys.value = [];
}
function toggleClear(key: string, clear: boolean) {
  clearSecretKeys.value = clear
    ? [...new Set([...clearSecretKeys.value, key])]
    : clearSecretKeys.value.filter((item) => item !== key);
}
async function save() {
  if (!selected.value || !name.value.trim() || !form.value?.validate()) {
    error.value = "请填写通道名称并修正配置";
    return;
  }
  busy.value = true;
  error.value = "";
  try {
    const payload = {
      name: name.value,
      provider_type: selectedType.value,
      config: config.value,
      clear_secret_keys: clearSecretKeys.value,
    };
    if (editing.value) await updateChannel(editing.value.id, payload);
    else await createChannel(payload);
    notice.value = editing.value ? "通道已更新" : "通道已创建，默认保持禁用";
    mode.value = "list";
    await load();
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "保存失败";
  } finally {
    busy.value = false;
  }
}
async function run(
  item: Channel,
  action: "enable" | "disable" | "archive" | "clone" | "test",
) {
  if (
    action === "archive" &&
    !globalThis.confirm(`归档“${item.name}”？引用该通道的目标将被禁用。`)
  )
    return;
  busy.value = true;
  error.value = "";
  try {
    const result = await channelAction(item.id, action);
    notice.value =
      action === "test"
        ? `测试任务已进入队列：${String(result.delivery_id)}`
        : "操作已完成";
    await load();
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "操作失败";
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <section class="channel-workspace">
    <header class="workspace-heading">
      <div>
        <p class="eyebrow">CHANNELS</p>
        <h1>
          {{ mode === "list" ? "推送通道" : editing ? "编辑通道" : "新建通道" }}
        </h1>
      </div>
      <div class="heading-actions">
        <button v-if="mode === 'form'" class="secondary" @click="mode = 'list'">
          返回列表
        </button>
        <button v-else class="secondary" @click="emit('close')">
          返回控制台
        </button>
        <button v-if="mode === 'list'" class="primary" @click="create">
          新建通道
        </button>
      </div>
    </header>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    <p v-if="notice" class="validation-success" role="status">{{ notice }}</p>

    <div v-if="mode === 'list'" class="channel-list" :aria-busy="loading">
      <p v-if="!loading && channels.length === 0" class="empty-list">
        尚未创建通道
      </p>
      <article v-for="item in channels" :key="item.id" class="channel-row">
        <div class="channel-main">
          <span :class="['status-dot', item.health.status]"></span>
          <div>
            <strong>{{ item.name }}</strong
            ><small
              >{{ item.provider_type }} · 配置 v{{ item.config_version }}</small
            >
          </div>
        </div>
        <span :class="['channel-state', { archived: item.archived_at }]">{{
          item.archived_at ? "已归档" : item.enabled ? "已启用" : "已禁用"
        }}</span>
        <div class="row-actions">
          <button
            class="secondary"
            :disabled="busy || !!item.archived_at"
            @click="edit(item)"
          >
            编辑
          </button>
          <button
            class="secondary"
            :disabled="busy || !!item.archived_at"
            @click="run(item, 'test')"
          >
            测试
          </button>
          <button
            class="secondary"
            :disabled="busy || !!item.archived_at"
            @click="run(item, 'clone')"
          >
            克隆
          </button>
          <button
            v-if="item.enabled"
            class="secondary"
            :disabled="busy || !!item.archived_at"
            @click="run(item, 'disable')"
          >
            禁用
          </button>
          <button
            v-else
            class="secondary"
            :disabled="busy || !!item.archived_at"
            @click="run(item, 'enable')"
          >
            启用
          </button>
          <button
            class="danger-command"
            :disabled="busy || !!item.archived_at"
            @click="run(item, 'archive')"
          >
            归档
          </button>
        </div>
      </article>
    </div>

    <template v-else>
      <div class="channel-basics">
        <label>通道名称<input v-model="name" maxlength="128" /></label>
        <label class="provider-picker"
          >Provider
          <select
            v-model="selectedType"
            :disabled="loading || !!editing"
            @change="selectProvider"
          >
            <option value="">选择 Provider</option>
            <option
              v-for="item in providers"
              :key="item.type"
              :value="item.type"
            >
              {{ item.display_name }}
            </option>
          </select>
          <small v-if="selected"
            >{{ selected.description }} · Schema v{{
              selected.schema_version
            }}</small
          >
        </label>
      </div>
      <DynamicForm
        v-if="selected"
        ref="form"
        v-model="config"
        :schema="selected.form"
        :set-secrets="setSecrets"
        :clear-secret-keys="clearSecretKeys"
        @toggle-secret-clear="toggleClear"
      />
      <footer class="form-actions">
        <button class="primary" :disabled="busy || !selected" @click="save">
          {{ busy ? "保存中..." : "保存通道" }}
        </button>
      </footer>
    </template>
  </section>
</template>
