<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";
import {
  Ban,
  BookOpen,
  KeyRound,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  Trash2,
} from "lucide-vue-next";
import { listChannels, type Channel } from "../../channels/api";
import { tokenAPI, type APIToken, type TokenInput } from "../../tokens/api";
import { scopeName } from "../../tokens/scopes";
import { formatDate } from "../../utils/date";
import { confirmAction } from "../../utils/confirm";
import ApiGuide from "./ApiGuide.vue";
import TokenFormDialog from "./TokenFormDialog.vue";
import TokenSecretDialog from "./TokenSecretDialog.vue";
import LifecycleBadge from "../../components/LifecycleBadge.vue";
import { useToast } from "../../composables/useToast";

type TokenStatus = "active" | "disabled" | "expired" | "revoked";

const items = ref<APIToken[]>([]);
const channels = ref<Channel[]>([]);
const activeTab = ref<"tokens" | "api">("tokens");
const search = ref("");
const statusFilter = ref<"" | TokenStatus>("");
const loading = ref(true);
const loadError = ref("");
const operationBusy = ref(false);
const formError = ref("");
const actionError = ref("");
const notice = ref("");
const toast = useToast();
watch(notice, (value) => {
  if (value) toast.success(value);
});
const formOpen = ref(false);
const editing = ref<APIToken | null>(null);
const secret = ref("");

const REVOKED_DELETE_DELAY_MS = 24 * 60 * 60 * 1000;

function deleteAvailableAt(item: APIToken): number | null {
  if (!item.revoked_at) return null;
  return new Date(item.revoked_at).getTime() + REVOKED_DELETE_DELAY_MS;
}

const statusLabels: Record<TokenStatus, string> = {
  active: "使用中",
  disabled: "已停用",
  expired: "已过期",
  revoked: "已撤销",
};

function tokenStatus(item: APIToken): TokenStatus {
  if (item.revoked_at) return "revoked";
  if (item.expires_at && new Date(item.expires_at).getTime() <= Date.now())
    return "expired";
  return item.enabled ? "active" : "disabled";
}

function tokenLifecycleState(
  item: APIToken,
): "enabled" | "disabled" | "expired" | "revoked" {
  const status = tokenStatus(item);
  return status === "active" ? "enabled" : status;
}

const counts = computed(() => ({
  total: items.value.length,
  active: items.value.filter((item) => tokenStatus(item) === "active").length,
  disabled: items.value.filter((item) => tokenStatus(item) === "disabled")
    .length,
  unavailable: items.value.filter((item) =>
    ["expired", "revoked"].includes(tokenStatus(item)),
  ).length,
}));

const filteredItems = computed(() => {
  const query = search.value.trim().toLocaleLowerCase();
  return items.value.filter((item) => {
    if (statusFilter.value && tokenStatus(item) !== statusFilter.value)
      return false;
    if (!query) return true;
    return `${item.name} ${item.prefix}`.toLocaleLowerCase().includes(query);
  });
});

async function load(showLoading = true) {
  if (showLoading) loading.value = true;
  try {
    const [tokens, channelItems] = await Promise.all([
      tokenAPI.list(),
      listChannels(),
    ]);
    items.value = tokens.items;
    channels.value = channelItems.filter((item) => !item.archived_at);
    loadError.value = "";
  } catch (reason) {
    loadError.value =
      reason instanceof Error ? reason.message : "无法加载访问令牌";
  } finally {
    loading.value = false;
  }
}

async function reloadTokens() {
  try {
    items.value = (await tokenAPI.list()).items;
    loadError.value = "";
  } catch (reason) {
    loadError.value =
      reason instanceof Error ? reason.message : "无法加载访问令牌";
  }
}

function openCreate() {
  editing.value = null;
  formError.value = "";
  formOpen.value = true;
}

function openEdit(item: APIToken) {
  editing.value = item;
  formError.value = "";
  formOpen.value = true;
}

function closeForm() {
  if (operationBusy.value) return;
  formOpen.value = false;
  editing.value = null;
  formError.value = "";
}

async function save(input: TokenInput) {
  operationBusy.value = true;
  formError.value = "";
  actionError.value = "";
  notice.value = "";
  try {
    if (editing.value) {
      await tokenAPI.update(editing.value.id, input);
      notice.value = `已保存“${input.name}”的设置`;
    } else {
      const created = await tokenAPI.create(input);
      secret.value = created.token;
      notice.value = `已创建“${input.name}”`;
    }
    formOpen.value = false;
    editing.value = null;
    await reloadTokens();
  } catch (reason) {
    formError.value = reason instanceof Error ? reason.message : "保存令牌失败";
  } finally {
    operationBusy.value = false;
  }
}

async function rotate(item: APIToken) {
  if (
    !(await confirmAction(`轮换“${item.name}”？旧令牌将立即失效。`, {
      title: "轮换访问令牌",
      confirmButtonText: "轮换令牌",
      type: "warning",
    }))
  )
    return;
  operationBusy.value = true;
  loadError.value = "";
  actionError.value = "";
  notice.value = "";
  try {
    secret.value = (await tokenAPI.rotate(item.id)).token;
    notice.value = `已轮换“${item.name}”`;
    await reloadTokens();
  } catch (reason) {
    loadError.value = reason instanceof Error ? reason.message : "轮换令牌失败";
  } finally {
    operationBusy.value = false;
  }
}

async function revoke(item: APIToken) {
  if (
    !(await confirmAction(`撤销“${item.name}”？此操作不可恢复。`, {
      title: "撤销访问令牌",
      confirmButtonText: "撤销令牌",
      type: "error",
    }))
  )
    return;
  operationBusy.value = true;
  loadError.value = "";
  actionError.value = "";
  notice.value = "";
  try {
    await tokenAPI.revoke(item.id);
    notice.value = `已撤销“${item.name}”`;
    await reloadTokens();
  } catch (reason) {
    loadError.value = reason instanceof Error ? reason.message : "撤销令牌失败";
  } finally {
    operationBusy.value = false;
  }
}

async function remove(item: APIToken) {
  actionError.value = "";
  notice.value = "";
  const availableAt = deleteAvailableAt(item);
  if (availableAt === null) {
    actionError.value = `仅已撤销的令牌可以删除`;
    return;
  }
  if (Date.now() < availableAt) {
    actionError.value = `“${item.name}”需在撤销满 24 小时后才能删除（预计 ${formatDate(new Date(availableAt).toISOString())} 后可删除）`;
    return;
  }
  if (
    !(await confirmAction(
      `永久删除已撤销的令牌“${item.name}”？此操作不可恢复。`,
      {
        title: "删除访问令牌",
        confirmButtonText: "删除令牌",
        type: "error",
      },
    ))
  )
    return;
  operationBusy.value = true;
  loadError.value = "";
  try {
    await tokenAPI.remove(item.id);
    notice.value = `已删除“${item.name}”`;
    await reloadTokens();
  } catch (reason) {
    actionError.value =
      reason instanceof Error ? reason.message : "删除令牌失败";
  } finally {
    operationBusy.value = false;
  }
}

onMounted(load);
</script>

<template>
  <section class="page-workspace token-workspace">
    <header class="page-heading token-page-heading">
      <div>
        <p class="eyebrow">开发者接入</p>
        <h1>访问令牌</h1>
        <p class="subtle">管理外部调用凭据与消息接入方式</p>
      </div>
      <button
        v-if="activeTab === 'tokens'"
        class="primary heading-command"
        @click="openCreate"
      >
        <Plus />创建令牌
      </button>
    </header>

    <div class="token-tabs" role="tablist" aria-label="访问令牌页面">
      <button
        role="tab"
        :aria-selected="activeTab === 'tokens'"
        :class="{ active: activeTab === 'tokens' }"
        @click="activeTab = 'tokens'"
      >
        <KeyRound />访问令牌
      </button>
      <button
        role="tab"
        :aria-selected="activeTab === 'api'"
        :class="{ active: activeTab === 'api' }"
        @click="activeTab = 'api'"
      >
        <BookOpen />API 调用
      </button>
    </div>

    <div v-if="activeTab === 'tokens'" role="tabpanel" class="token-panel">
      <div class="token-metrics" aria-label="令牌统计">
        <div>
          <span>全部</span><strong>{{ counts.total }}</strong>
        </div>
        <div>
          <span>使用中</span><strong>{{ counts.active }}</strong>
        </div>
        <div>
          <span>已停用</span><strong>{{ counts.disabled }}</strong>
        </div>
        <div>
          <span>过期或撤销</span><strong>{{ counts.unavailable }}</strong>
        </div>
      </div>

      <div class="token-toolbar">
        <label class="token-search">
          <span class="sr-only">搜索令牌</span>
          <Search />
          <input v-model="search" placeholder="搜索名称或令牌前缀" />
        </label>
        <select v-model="statusFilter" aria-label="筛选令牌状态">
          <option value="">全部状态</option>
          <option value="active">使用中</option>
          <option value="disabled">已停用</option>
          <option value="expired">已过期</option>
          <option value="revoked">已撤销</option>
        </select>
        <span class="token-result-count"
          >{{ filteredItems.length }} 个令牌</span
        >
      </div>

      <p v-if="notice" class="success-note" role="status">{{ notice }}</p>
      <p v-if="actionError" class="form-error" role="alert">
        {{ actionError }}
      </p>
      <div v-if="loadError" class="load-error" role="alert">
        <p class="form-error">{{ loadError }}</p>
        <button class="secondary" @click="load()">重新加载</button>
      </div>

      <div class="token-list" :aria-busy="loading">
        <div class="token-list-header" aria-hidden="true">
          <span>令牌</span><span>权限与限制</span><span>使用情况</span
          ><span>状态</span><span>操作</span>
        </div>
        <p v-if="loading" class="empty-list">正在加载访问令牌...</p>
        <div
          v-for="item in filteredItems"
          v-else
          :key="item.id"
          :class="[
            'token-list-row',
            'lifecycle-row',
            `is-${tokenLifecycleState(item)}`,
          ]"
        >
          <div class="token-identity">
            <strong>{{ item.name }}</strong>
            <code>{{ item.prefix }}...</code>
            <small>创建于 {{ formatDate(item.created_at) }}</small>
          </div>
          <div class="token-capabilities">
            <div class="scope-summary">
              <span v-for="scope in item.scopes" :key="scope">{{
                scopeName(scope)
              }}</span>
            </div>
            <small>{{ item.rate_per_second }}/秒 · 突发 {{ item.burst }}</small>
          </div>
          <div class="token-activity">
            <span>最近使用</span>
            <strong>{{
              item.last_used_at ? formatDate(item.last_used_at) : "从未使用"
            }}</strong>
            <small
              >过期：{{
                item.expires_at ? formatDate(item.expires_at) : "永不过期"
              }}</small
            >
          </div>
          <LifecycleBadge
            :state="tokenLifecycleState(item)"
            :label="statusLabels[tokenStatus(item)]"
          />
          <div class="token-actions">
            <button
              type="button"
              class="icon-button"
              :disabled="operationBusy || Boolean(item.revoked_at)"
              :aria-label="`编辑 ${item.name}`"
              title="编辑"
              @click="openEdit(item)"
            >
              <Pencil />
            </button>
            <button
              type="button"
              class="icon-button"
              :disabled="operationBusy || Boolean(item.revoked_at)"
              :aria-label="`轮换 ${item.name}`"
              title="轮换令牌"
              @click="rotate(item)"
            >
              <RefreshCw />
            </button>
            <button
              v-if="!item.revoked_at"
              type="button"
              class="icon-button danger-icon"
              :disabled="operationBusy"
              :aria-label="`撤销 ${item.name}`"
              title="撤销令牌"
              @click="revoke(item)"
            >
              <Ban />
            </button>
            <button
              v-else
              type="button"
              class="icon-button danger-icon"
              :disabled="operationBusy"
              :aria-label="`删除 ${item.name}`"
              title="删除令牌（撤销满 24 小时后可删除）"
              @click="remove(item)"
            >
              <Trash2 />
            </button>
          </div>
        </div>
        <p v-if="!loading && !filteredItems.length" class="empty-list">
          {{ items.length ? "没有符合筛选条件的令牌" : "尚未创建访问令牌" }}
        </p>
      </div>
    </div>

    <ApiGuide v-else role="tabpanel" />

    <TokenFormDialog
      v-if="formOpen"
      :item="editing"
      :channels="channels"
      :busy="operationBusy"
      :error="formError"
      @close="closeForm"
      @submit="save"
    />
    <TokenSecretDialog v-if="secret" :secret="secret" @close="secret = ''" />
  </section>
</template>
