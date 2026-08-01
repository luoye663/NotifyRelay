<script setup lang="ts">
import { onMounted, ref } from "vue";
import { routeAPI, type Route } from "../../routes/api";
import { useAuthStore } from "../../stores/auth";

defineEmits<{ close: [] }>();
const auth = useAuthStore();
const items = ref<Route[]>([]);
const selected = ref<Route | null>(null);
const source = ref("");
const sample = ref(
  '{"title":"CPU high","content":"95%","level":"critical","source":"monitor","route_key":"ops","tags":["env:prod"],"metadata":{"service":"api"}}',
);
const result = ref("");
const error = ref("");
const busy = ref(false);
function blank(): Route {
  return {
    name: "新路由",
    priority: 100,
    enabled: true,
    stop_on_match: false,
    match: { all: [], any: [], none: [] },
    targets: [],
  };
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
async function load() {
  items.value = (await routeAPI.list(auth.csrfToken)).items;
}
function edit(item?: Route) {
  selected.value = item ? globalThis.structuredClone(item) : blank();
  source.value = JSON.stringify(selected.value, null, 2);
}
async function save() {
  await run(async () => {
    const value = JSON.parse(source.value) as Route;
    const saved = value.id
      ? await routeAPI.update(auth.csrfToken, value.id, value)
      : await routeAPI.create(auth.csrfToken, value);
    selected.value = null;
    await load();
    if (!items.value.some((item) => item.id === saved.id))
      items.value.push(saved);
  });
}
async function remove(item: Route) {
  if (!item.id || !globalThis.confirm(`删除 ${item.name}？`)) return;
  await run(async () => {
    await routeAPI.remove(auth.csrfToken, item.id!);
    await load();
  });
}
async function move(index: number, offset: number) {
  const next = index + offset;
  if (next < 0 || next >= items.value.length) return;
  const copy = [...items.value];
  [copy[index], copy[next]] = [copy[next]!, copy[index]!];
  await run(async () => {
    await routeAPI.reorder(
      auth.csrfToken,
      copy.map((item) => item.id!),
    );
    await load();
  });
}
async function testMatch() {
  await run(async () => {
    result.value = JSON.stringify(
      await routeAPI.test(auth.csrfToken, JSON.parse(sample.value)),
      null,
      2,
    );
  });
}
onMounted(() => run(load));
</script>

<template>
  <section class="channel-workspace">
    <header class="workspace-heading">
      <div>
        <p class="eyebrow">ROUTING</p>
        <h1>路由规则</h1>
      </div>
      <div class="heading-actions">
        <button class="primary" @click="edit()">新建</button
        ><button class="secondary" @click="$router.push('/')">返回</button>
      </div>
    </header>
    <p v-if="error" class="form-error">{{ error }}</p>
    <div class="channel-list">
      <article
        v-for="(item, index) in items"
        :key="item.id"
        class="channel-row"
      >
        <div class="channel-main">
          <div>
            <strong>{{ item.name }}</strong
            ><small
              >Priority {{ item.priority }} ·
              {{ item.targets.length }} 个目标</small
            >
          </div>
        </div>
        <span class="channel-state">{{ item.enabled ? "启用" : "停用" }}</span>
        <div class="row-actions">
          <button class="secondary" title="上移" @click="move(index, -1)">
            ↑</button
          ><button class="secondary" title="下移" @click="move(index, 1)">
            ↓</button
          ><button class="secondary" @click="edit(item)">编辑</button
          ><button class="danger-command" @click="remove(item)">删除</button>
        </div>
      </article>
    </div>
    <section class="route-test">
      <h2>测试匹配</h2>
      <textarea v-model="sample" class="code-input"></textarea
      ><button class="secondary" :disabled="busy" @click="testMatch">
        运行测试
      </button>
      <pre v-if="result">{{ result }}</pre>
    </section>
    <div v-if="selected" class="route-editor">
      <h2>{{ selected.id ? "编辑路由" : "新建路由" }}</h2>
      <textarea v-model="source" class="code-input"></textarea>
      <div class="form-actions">
        <button class="secondary" @click="selected = null">取消</button
        ><button class="primary" :disabled="busy" @click="save">保存</button>
      </div>
    </div>
  </section>
</template>
