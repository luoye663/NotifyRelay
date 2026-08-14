<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ArrowLeft, MoreHorizontal, Plus, Save } from "lucide-vue-next";
import DynamicForm from "../../components/DynamicForm.vue";
import LifecycleBadge from "../../components/LifecycleBadge.vue";
import {
  channelAction,
  createChannel,
  listChannels,
  updateChannel,
  type Channel,
} from "../../channels/api";
import { listProviderTypes } from "../../providers/api";
import type { ProviderDefinition } from "../../providers/types";
import { displayStatus } from "../../utils/display";
import { confirmAction } from "../../utils/confirm";

const providers = ref<ProviderDefinition[]>([]);
const channels = ref<Channel[]>([]);
const route = useRoute();
const router = useRouter();
const providerFilter = ref(String(route.query.provider ?? ""));
const stateFilter = ref(String(route.query.state ?? ""));
const healthFilter = ref(String(route.query.health ?? ""));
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
const openMenuId = ref<string | null>(null);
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
const filteredChannels = computed(() =>
  channels.value.filter((item) => {
    const state = item.archived_at
      ? "archived"
      : item.enabled
        ? "enabled"
        : "disabled";
    return (
      (!providerFilter.value || item.provider_type === providerFilter.value) &&
      (!stateFilter.value || state === stateFilter.value) &&
      (!healthFilter.value || item.health.status === healthFilter.value)
    );
  }),
);
const hasFilters = computed(() =>
  Boolean(providerFilter.value || stateFilter.value || healthFilter.value),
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
async function applyFilters() {
  await router.replace({
    query: Object.fromEntries(
      Object.entries({
        provider: providerFilter.value,
        state: stateFilter.value,
        health: healthFilter.value,
      }).filter(([, value]) => value),
    ),
  });
}
async function clearFilters() {
  providerFilter.value = "";
  stateFilter.value = "";
  healthFilter.value = "";
  await applyFilters();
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
function toggleRowMenu(id: string, event: Event) {
  const isOpen = (event.currentTarget as HTMLDetailsElement).open;
  if (isOpen) openMenuId.value = id;
  else if (openMenuId.value === id) openMenuId.value = null;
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
    !(await confirmAction(`归档“${item.name}”？引用该通道的目标将被禁用。`, {
      title: "归档通道",
      confirmButtonText: "归档",
      type: "warning",
    }))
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
  <section
    :class="[
      'channel-workspace',
      { 'channel-editor-workspace': mode === 'form' },
    ]"
  >
    <header class="workspace-heading channel-page-heading">
      <div>
        <p class="eyebrow">通知通道</p>
        <h1>
          {{ mode === "list" ? "推送通道" : editing ? "编辑通道" : "新建通道" }}
        </h1>
      </div>
      <div class="heading-actions">
        <button
          v-if="mode === 'form'"
          class="secondary icon-command"
          type="button"
          @click="mode = 'list'"
        >
          <ArrowLeft />返回列表
        </button>
        <button
          v-if="mode === 'list'"
          class="primary icon-command"
          @click="create"
        >
          <Plus />新建通道
        </button>
      </div>
    </header>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    <p v-if="notice" class="validation-success" role="status">{{ notice }}</p>

    <template v-if="mode === 'list'">
      <form class="filter-bar" @submit.prevent="applyFilters">
        <label
          >服务提供方<select
            v-model="providerFilter"
            aria-label="通道服务提供方"
          >
            <option value="">全部服务提供方</option>
            <option
              v-for="item in providers"
              :key="item.type"
              :value="item.type"
            >
              {{ item.display_name }}
            </option>
          </select></label
        >
        <label
          >状态<select v-model="stateFilter" aria-label="通道状态">
            <option value="">全部状态</option>
            <option value="enabled">已启用</option>
            <option value="disabled">已禁用</option>
            <option value="archived">已归档</option>
          </select></label
        >
        <label
          >健康状态<select v-model="healthFilter" aria-label="通道健康状态">
            <option value="">全部健康状态</option>
            <option value="unknown">未知</option>
            <option value="healthy">正常</option>
            <option value="degraded">降级</option>
            <option value="error">异常</option>
          </select></label
        >
        <button class="primary">筛选</button>
        <button
          v-if="hasFilters"
          type="button"
          class="secondary"
          @click="clearFilters"
        >
          清除筛选
        </button>
        <span class="list-result-count"
          >{{ filteredChannels.length }} 个通道</span
        >
      </form>
      <div class="channel-list" :aria-busy="loading">
        <p v-if="!loading && filteredChannels.length === 0" class="empty-list">
          暂无匹配通道
        </p>
        <article
          v-for="item in filteredChannels"
          :key="item.id"
          :class="[
            'channel-row',
            'lifecycle-row',
            item.archived_at
              ? 'is-archived'
              : item.enabled
                ? 'is-enabled'
                : 'is-disabled',
          ]"
        >
          <div class="channel-main">
            <span
              :class="['status-dot', item.health.status]"
              :title="`健康状态：${displayStatus(item.health.status)}`"
              aria-hidden="true"
            ></span>
            <div>
              <strong>{{ item.name }}</strong
              ><small
                >{{ item.provider_type }} · 配置 v{{
                  item.config_version
                }}</small
              >
            </div>
          </div>
          <span class="sr-only"
            >健康状态：{{ displayStatus(item.health.status) }}</span
          >
          <LifecycleBadge
            :state="
              item.archived_at
                ? 'archived'
                : item.enabled
                  ? 'enabled'
                  : 'disabled'
            "
            :label="
              item.archived_at ? '已归档' : item.enabled ? '已启用' : '已禁用'
            "
          />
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
              v-if="!item.archived_at"
              class="lifecycle-switch"
              type="button"
              role="switch"
              :aria-checked="item.enabled"
              :aria-label="`${item.enabled ? '禁用' : '启用'}通道 ${item.name}`"
              :title="item.enabled ? '暂停通道投递' : '启用通道投递'"
              :disabled="busy"
              @click="run(item, item.enabled ? 'disable' : 'enable')"
            ></button>
            <details
              class="row-menu"
              :open="openMenuId === item.id"
              @toggle="toggleRowMenu(item.id, $event)"
            >
              <summary title="更多操作" aria-label="更多操作">
                <MoreHorizontal />
              </summary>
              <div>
                <button
                  class="secondary"
                  :disabled="busy || !!item.archived_at"
                  @click="run(item, 'clone')"
                >
                  克隆通道
                </button>
                <button
                  class="danger-command"
                  :disabled="busy || !!item.archived_at"
                  @click="run(item, 'archive')"
                >
                  归档通道
                </button>
              </div>
            </details>
          </div>
        </article>
      </div>
    </template>

    <form v-else class="channel-editor-form" novalidate @submit.prevent="save">
      <section class="form-section channel-identity-section">
        <header>
          <h2>基础信息</h2>
        </header>
        <div class="field-grid channel-basics">
          <label>通道名称<input v-model="name" maxlength="128" /></label>
          <label class="provider-picker"
            >服务提供方
            <select
              v-model="selectedType"
              :disabled="loading || !!editing"
              @change="selectProvider"
            >
              <option value="">选择服务提供方</option>
              <option
                v-for="item in providers"
                :key="item.type"
                :value="item.type"
              >
                {{ item.display_name }}
              </option>
            </select>
            <small v-if="selected" class="provider-description"
              >{{ selected.description }} · 配置版本 v{{
                selected.schema_version
              }}</small
            >
          </label>
        </div>
      </section>
      <DynamicForm
        v-if="selected"
        ref="form"
        v-model="config"
        :schema="selected.form"
        :set-secrets="setSecrets"
        :clear-secret-keys="clearSecretKeys"
        @toggle-secret-clear="toggleClear"
      />
      <footer class="form-actions channel-form-actions">
        <button
          class="secondary"
          type="button"
          :disabled="busy"
          @click="mode = 'list'"
        >
          取消
        </button>
        <button class="primary icon-command" :disabled="busy || !selected">
          <Save />{{ busy ? "保存中..." : "保存通道" }}
        </button>
      </footer>
    </form>
  </section>
</template>
