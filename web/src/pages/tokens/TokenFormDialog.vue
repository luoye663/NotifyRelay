<script setup lang="ts">
import {
  computed,
  nextTick,
  onBeforeUnmount,
  onMounted,
  reactive,
  ref,
  watch,
} from "vue";
import { X } from "lucide-vue-next";
import type { Channel } from "../../channels/api";
import type { APIToken, TokenInput, TokenScope } from "../../tokens/api";
import { TOKEN_SCOPES } from "../../tokens/scopes";

const props = defineProps<{
  item: APIToken | null;
  channels: Channel[];
  busy: boolean;
  error: string;
}>();
const emit = defineEmits<{
  close: [];
  submit: [input: TokenInput];
}>();

const defaults: TokenInput = {
  name: "",
  scopes: ["messages:send", "messages:read:self"],
  allowed_channel_ids: [],
  default_route_key: "",
  reject_if_no_route: false,
  rate_per_second: 100,
  burst: 200,
  enabled: true,
  expires_at: null,
};
const form = reactive<TokenInput>({
  ...defaults,
  scopes: [...defaults.scopes],
});
const expiresLocal = ref("");
const nameInput = ref<{ focus: () => void }>();
const editing = computed(() => Boolean(props.item));
const canSubmit = computed(
  () => form.name.trim().length > 0 && form.scopes.length > 0,
);

function toLocalInput(value: string | null) {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";
  const pad = (part: number) => String(part).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function reset(item: APIToken | null) {
  Object.assign(form, defaults, {
    name: item?.name ?? defaults.name,
    scopes: [...(item?.scopes ?? defaults.scopes)],
    allowed_channel_ids: [...(item?.allowed_channel_ids ?? [])],
    default_route_key: item?.default_route_key ?? defaults.default_route_key,
    reject_if_no_route: item?.reject_if_no_route ?? defaults.reject_if_no_route,
    rate_per_second: item?.rate_per_second ?? defaults.rate_per_second,
    burst: item?.burst ?? defaults.burst,
    enabled: item?.enabled ?? defaults.enabled,
    expires_at: item?.expires_at ?? defaults.expires_at,
  });
  expiresLocal.value = toLocalInput(item?.expires_at ?? null);
  void nextTick(() => nameInput.value?.focus());
}

function addScope(scope: TokenScope) {
  if (!form.scopes.includes(scope)) form.scopes.push(scope);
}

function removeScope(scope: TokenScope) {
  form.scopes = form.scopes.filter((item) => item !== scope);
}

function toggleScope(scope: TokenScope) {
  if (form.scopes.includes(scope)) {
    removeScope(scope);
    if (scope === "messages:send") {
      removeScope("messages:send:direct");
      removeScope("messages:send:routes-and-direct");
      form.allowed_channel_ids = [];
    }
    if (scope === "messages:send:direct") {
      removeScope("messages:send:routes-and-direct");
      form.allowed_channel_ids = [];
    }
    return;
  }
  addScope(scope);
  if (scope === "messages:send:direct") addScope("messages:send");
  if (scope === "messages:send:routes-and-direct") {
    addScope("messages:send");
    addScope("messages:send:direct");
  }
}

function submit() {
  if (!canSubmit.value) return;
  emit("submit", {
    name: form.name.trim(),
    scopes: [...form.scopes],
    allowed_channel_ids: [...form.allowed_channel_ids],
    default_route_key: form.default_route_key.trim(),
    reject_if_no_route: form.reject_if_no_route,
    rate_per_second: form.rate_per_second,
    burst: form.burst,
    enabled: form.enabled,
    expires_at: expiresLocal.value
      ? new Date(expiresLocal.value).toISOString()
      : null,
  });
}

function close() {
  if (!props.busy) emit("close");
}

function onKeydown(event: { key: string }) {
  if (event.key === "Escape") close();
}

watch(() => props.item, reset, { immediate: true });
onMounted(() => globalThis.document.addEventListener("keydown", onKeydown));
onBeforeUnmount(() =>
  globalThis.document.removeEventListener("keydown", onKeydown),
);
</script>

<template>
  <Teleport to="body">
    <div class="dialog-backdrop" @click.self="close">
      <section
        class="token-form-dialog"
        role="dialog"
        aria-modal="true"
        :aria-labelledby="editing ? 'edit-token-title' : 'create-token-title'"
      >
        <header class="dialog-heading">
          <div>
            <p class="eyebrow">访问控制</p>
            <h2 :id="editing ? 'edit-token-title' : 'create-token-title'">
              {{ editing ? "编辑访问令牌" : "创建访问令牌" }}
            </h2>
          </div>
          <button
            type="button"
            class="icon-button"
            aria-label="关闭"
            title="关闭"
            :disabled="busy"
            @click="close"
          >
            <X />
          </button>
        </header>

        <form class="token-form" @submit.prevent="submit">
          <section class="token-form-section">
            <div class="section-title">
              <h3>基本信息</h3>
              <p>用清晰的名称标记调用方或使用场景。</p>
            </div>
            <div class="token-field-grid">
              <label class="full-field">
                名称
                <input
                  ref="nameInput"
                  v-model="form.name"
                  required
                  maxlength="128"
                  placeholder="例如：生产环境部署通知"
                />
              </label>
              <label>
                过期时间
                <input v-model="expiresLocal" type="datetime-local" />
                <small>留空表示永不过期</small>
              </label>
              <label v-if="editing" class="switch-field">
                <span>令牌状态</span>
                <span class="check-row">
                  <input v-model="form.enabled" type="checkbox" />启用此令牌
                </span>
              </label>
            </div>
          </section>

          <section class="token-form-section">
            <div class="section-title">
              <h3>权限范围</h3>
              <p>仅授予调用方实际需要的最小权限。</p>
            </div>
            <div class="scope-options">
              <label
                v-for="scope in TOKEN_SCOPES"
                :key="scope.value"
                class="scope-option"
              >
                <input
                  type="checkbox"
                  :checked="form.scopes.includes(scope.value)"
                  @change="toggleScope(scope.value)"
                />
                <span>
                  <strong>{{ scope.name }}</strong>
                  <code>{{ scope.value }}</code>
                  <small>{{ scope.description }}</small>
                </span>
              </label>
            </div>
            <p v-if="!form.scopes.length" class="field-error" role="alert">
              至少选择一个权限范围
            </p>
          </section>

          <section class="token-form-section">
            <div class="section-title">
              <h3>路由与直接投递</h3>
              <p>默认路由键会在请求未提供 route_key 时自动使用。</p>
            </div>
            <label>
              默认路由键
              <input
                v-model="form.default_route_key"
                maxlength="256"
                placeholder="例如：operations"
              />
            </label>
            <label class="check-row token-checkbox">
              <input v-model="form.reject_if_no_route" type="checkbox" />
              无匹配路由时拒绝请求
            </label>
            <fieldset
              class="channel-allowlist"
              :disabled="!form.scopes.includes('messages:send:direct')"
            >
              <legend>直接投递通道允许列表</legend>
              <p class="section-help">
                只有被选中的通道可以通过 channel_ids 直接投递。
              </p>
              <div v-if="channels.length" class="channel-options">
                <label
                  v-for="channel in channels"
                  :key="channel.id"
                  class="check-row"
                >
                  <input
                    v-model="form.allowed_channel_ids"
                    type="checkbox"
                    :value="channel.id"
                  />{{ channel.name }}
                </label>
              </div>
              <p v-else class="empty-inline">当前没有可用通知通道</p>
            </fieldset>
          </section>

          <section class="token-form-section">
            <div class="section-title">
              <h3>流量限制</h3>
              <p>限制此令牌可占用的接入容量。</p>
            </div>
            <div class="token-field-grid">
              <label>
                每秒速率
                <input
                  v-model.number="form.rate_per_second"
                  type="number"
                  min="0.1"
                  max="10000"
                  step="0.1"
                  required
                />
              </label>
              <label>
                突发容量
                <input
                  v-model.number="form.burst"
                  type="number"
                  min="1"
                  max="100000"
                  required
                />
              </label>
            </div>
          </section>

          <p v-if="error" class="form-error" role="alert">{{ error }}</p>
          <footer class="dialog-actions">
            <button
              type="button"
              class="secondary"
              :disabled="busy"
              @click="close"
            >
              取消
            </button>
            <button class="primary" :disabled="busy || !canSubmit">
              {{ busy ? "正在保存..." : editing ? "保存更改" : "创建令牌" }}
            </button>
          </footer>
        </form>
      </section>
    </div>
  </Teleport>
</template>
