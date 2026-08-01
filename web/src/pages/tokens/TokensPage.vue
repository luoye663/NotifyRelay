<script setup lang="ts">
import { onMounted, reactive, ref } from "vue";
import { listChannels, type Channel } from "../../channels/api";
import { useAuthStore } from "../../stores/auth";
import { tokenAPI, type APIToken, type TokenInput } from "../../tokens/api";

defineEmits<{ close: [] }>();
const auth = useAuthStore();
const items = ref<APIToken[]>([]);
const channels = ref<Channel[]>([]);
const editing = ref<string | null>(null);
const secret = ref("");
const expiresLocal = ref("");
const busy = ref(false);
const error = ref("");
const scopes = [
  "messages:send",
  "messages:read:self",
  "messages:send:direct",
  "messages:send:routes-and-direct",
];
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

async function load() {
  const [tokens, channelItems] = await Promise.all([
    tokenAPI.list(auth.csrfToken),
    listChannels(),
  ]);
  items.value = tokens.items;
  channels.value = channelItems.filter((item: Channel) => !item.archived_at);
}
function reset() {
  editing.value = null;
  Object.assign(form, defaults, {
    scopes: [...defaults.scopes],
    allowed_channel_ids: [],
  });
  expiresLocal.value = "";
}
function edit(item: APIToken) {
  editing.value = item.id;
  Object.assign(form, item, {
    scopes: [...item.scopes],
    allowed_channel_ids: [...item.allowed_channel_ids],
  });
  expiresLocal.value = item.expires_at ? item.expires_at.slice(0, 16) : "";
}
async function run(action: () => Promise<void>) {
  busy.value = true;
  error.value = "";
  try {
    await action();
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "请求失败";
  } finally {
    busy.value = false;
  }
}
async function save() {
  await run(async () => {
    form.expires_at = expiresLocal.value
      ? new Date(expiresLocal.value).toISOString()
      : null;
    if (editing.value)
      await tokenAPI.update(auth.csrfToken, editing.value, form);
    else
      secret.value = (await tokenAPI.create(auth.csrfToken, form)).token ?? "";
    reset();
    await load();
  });
}
async function rotate(item: APIToken) {
  if (!globalThis.confirm(`轮换 ${item.name}？旧 Token 将立即失效。`)) return;
  await run(async () => {
    secret.value = (await tokenAPI.rotate(auth.csrfToken, item.id)).token;
    await load();
  });
}
async function revoke(item: APIToken) {
  if (!globalThis.confirm(`撤销 ${item.name}？此操作不可恢复。`)) return;
  await run(async () => {
    await tokenAPI.revoke(auth.csrfToken, item.id);
    await load();
  });
}
function toggleScope(scope: string) {
  const index = form.scopes.indexOf(scope);
  if (index >= 0) form.scopes.splice(index, 1);
  else form.scopes.push(scope);
  if (scope === "messages:send:routes-and-direct" && index < 0) {
    for (const required of ["messages:send", "messages:send:direct"])
      if (!form.scopes.includes(required)) form.scopes.push(required);
  }
  if (!form.scopes.includes("messages:send:direct")) {
    form.allowed_channel_ids = [];
    form.scopes = form.scopes.filter(
      (item) => item !== "messages:send:routes-and-direct",
    );
  }
}
onMounted(() => run(load));
</script>

<template>
  <section class="channel-workspace">
    <header class="workspace-heading">
      <div>
        <p class="eyebrow">ACCESS CONTROL</p>
        <h1>API Token</h1>
      </div>
      <button class="secondary" @click="$router.push('/')">返回</button>
    </header>
    <p v-if="error" class="form-error">{{ error }}</p>
    <div class="token-layout">
      <form class="template-fields" @submit.prevent="save">
        <h2>{{ editing ? "编辑 Token" : "创建 Token" }}</h2>
        <label
          >名称<input v-model="form.name" required maxlength="128"
        /></label>
        <fieldset>
          <legend>权限范围</legend>
          <label v-for="scope in scopes" :key="scope" class="check-row">
            <input
              type="checkbox"
              :checked="form.scopes.includes(scope)"
              @change="toggleScope(scope)"
            />{{ scope }}
          </label>
        </fieldset>
        <fieldset :disabled="!form.scopes.includes('messages:send:direct')">
          <legend>直接通道允许列表</legend>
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
        </fieldset>
        <div class="channel-basics">
          <label
            >默认 Route Key<input
              v-model="form.default_route_key"
              maxlength="256"
          /></label>
          <label
            >每秒速率<input
              v-model.number="form.rate_per_second"
              type="number"
              min="0.1"
              max="10000"
              step="0.1"
          /></label>
          <label
            >Burst<input
              v-model.number="form.burst"
              type="number"
              min="1"
              max="100000"
          /></label>
          <label
            >过期时间<input v-model="expiresLocal" type="datetime-local"
          /></label>
        </div>
        <label class="check-row"
          ><input
            v-model="form.reject_if_no_route"
            type="checkbox"
          />无匹配路由时拒绝请求</label
        >
        <label v-if="editing" class="check-row"
          ><input v-model="form.enabled" type="checkbox" />启用</label
        >
        <div class="form-actions">
          <button v-if="editing" type="button" class="secondary" @click="reset">
            取消
          </button>
          <button class="primary" :disabled="busy">
            {{ editing ? "保存" : "创建" }}
          </button>
        </div>
      </form>
      <div class="channel-list">
        <article
          v-for="item in items"
          :key="item.id"
          class="channel-row token-row"
        >
          <div class="channel-main">
            <div>
              <strong>{{ item.name }}</strong
              ><small
                >{{ item.prefix }} · {{ item.rate_per_second }}/s · burst
                {{ item.burst }}</small
              ><small>{{ item.scopes.join(", ") }}</small>
            </div>
          </div>
          <span class="channel-state">{{
            item.revoked_at ? "已撤销" : item.enabled ? "启用" : "停用"
          }}</span>
          <div class="row-actions">
            <button
              class="secondary"
              :disabled="!!item.revoked_at"
              @click="edit(item)"
            >
              编辑</button
            ><button
              class="secondary"
              :disabled="!!item.revoked_at"
              @click="rotate(item)"
            >
              轮换</button
            ><button
              class="danger-command"
              :disabled="!!item.revoked_at"
              @click="revoke(item)"
            >
              撤销
            </button>
          </div>
        </article>
      </div>
    </div>
    <div
      v-if="secret"
      class="token-dialog"
      role="dialog"
      aria-modal="true"
      aria-label="一次性 API Token"
    >
      <div>
        <h2>API Token 仅显示一次</h2>
        <textarea class="code-input" readonly :value="secret"></textarea
        ><button class="primary" @click="secret = ''">关闭</button>
      </div>
    </div>
  </section>
</template>
