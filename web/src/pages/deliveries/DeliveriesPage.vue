<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from "vue";
import { deliveryAPI, type Delivery } from "../../deliveries/api";

defineEmits<{ close: [] }>();
const mode = ref<"all" | "dead">("all");
const items = ref<Delivery[]>([]);
const selected = ref<Delivery | null>(null);
const checked = ref<string[]>([]);
const busy = ref(false);
const error = ref("");
let timer = 0;

async function load() {
  try {
    items.value = (await deliveryAPI.list(mode.value === "dead")).items;
    if (selected.value)
      selected.value = await deliveryAPI.get(selected.value.id);
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "无法加载投递任务";
  }
}
async function switchMode(value: "all" | "dead") {
  mode.value = value;
  selected.value = null;
  checked.value = [];
  await load();
}
async function inspect(item: Delivery) {
  selected.value = await deliveryAPI.get(item.id);
}
async function act(item: Delivery, action: "retry-now" | "replay" | "cancel") {
  busy.value = true;
  error.value = "";
  try {
    await deliveryAPI.action(item.id, action);
    selected.value = null;
    await load();
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "操作失败";
  } finally {
    busy.value = false;
  }
}
async function batch(action: "replay" | "cancel") {
  if (!checked.value.length) return;
  busy.value = true;
  try {
    await deliveryAPI.batch(checked.value, action);
    checked.value = [];
    await load();
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "批量操作失败";
  } finally {
    busy.value = false;
  }
}
function toggle(id: string, value: boolean) {
  checked.value = value
    ? [...new Set([...checked.value, id])]
    : checked.value.filter((item) => item !== id);
}
onMounted(async () => {
  await load();
  timer = globalThis.setInterval(load, 2000);
});
onBeforeUnmount(() => globalThis.clearInterval(timer));
</script>

<template>
  <section class="channel-workspace">
    <header class="workspace-heading">
      <div>
        <p class="eyebrow">DELIVERIES</p>
        <h1>投递任务</h1>
      </div>
      <div class="heading-actions">
        <button
          :class="mode === 'all' ? 'primary' : 'secondary'"
          @click="switchMode('all')"
        >
          全部
        </button>
        <button
          :class="mode === 'dead' ? 'primary' : 'secondary'"
          @click="switchMode('dead')"
        >
          死信
        </button>
        <button class="secondary" @click="$emit('close')">返回</button>
      </div>
    </header>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    <div v-if="mode === 'dead' && checked.length" class="heading-actions">
      <button class="secondary" :disabled="busy" @click="batch('replay')">
        重放所选
      </button>
      <button class="danger-command" :disabled="busy" @click="batch('cancel')">
        取消所选
      </button>
    </div>
    <div class="channel-list">
      <p v-if="!items.length" class="empty-list">暂无投递任务</p>
      <article v-for="item in items" :key="item.id" class="channel-row">
        <input
          v-if="mode === 'dead'"
          type="checkbox"
          :checked="checked.includes(item.id)"
          :aria-label="`选择 ${item.id}`"
          @change="toggle(item.id, ($event.target as HTMLInputElement).checked)"
        />
        <div class="channel-main">
          <span :class="['status-dot', item.status]"></span>
          <div>
            <strong>{{ item.channel_name }}</strong
            ><small
              >{{ item.provider_type }} · {{ item.kind }} ·
              {{ item.attempt_count }}/{{ item.max_attempts }}</small
            >
          </div>
        </div>
        <span class="channel-state">{{ item.status }}</span>
        <div class="row-actions">
          <button class="secondary" @click="inspect(item)">详情</button>
          <button
            v-if="item.status === 'retry'"
            class="secondary"
            :disabled="busy"
            @click="act(item, 'retry-now')"
          >
            立即重试
          </button>
          <button
            v-if="item.status === 'dead'"
            class="secondary"
            :disabled="busy"
            @click="act(item, 'replay')"
          >
            重放
          </button>
          <button
            v-if="
              ['pending', 'processing', 'retry', 'dead'].includes(item.status)
            "
            class="danger-command"
            :disabled="busy"
            @click="act(item, 'cancel')"
          >
            取消
          </button>
        </div>
      </article>
    </div>
    <section v-if="selected" class="route-test">
      <div class="workspace-heading">
        <div>
          <h2>{{ selected.id }}</h2>
          <p>
            {{ selected.last_error_code }} {{ selected.last_error_message }}
          </p>
        </div>
        <button class="secondary" @click="selected = null">关闭</button>
      </div>
      <div class="channel-list">
        <article
          v-for="attempt in selected.attempts"
          :key="attempt.id"
          class="channel-row"
        >
          <div class="channel-main">
            <div>
              <strong
                >Attempt {{ attempt.attempt_no }} ·
                {{ attempt.outcome }}</strong
              ><small
                >{{ new Date(attempt.started_at).toLocaleString() }} ·
                {{ attempt.duration_ms ?? 0 }}ms</small
              >
            </div>
          </div>
          <span class="channel-state"
            >HTTP {{ attempt.http_status ?? "-" }}</span
          >
          <small>{{ attempt.provider_code }} {{ attempt.error_message }}</small>
        </article>
      </div>
    </section>
  </section>
</template>
