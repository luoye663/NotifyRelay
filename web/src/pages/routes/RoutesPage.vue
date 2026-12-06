<script setup lang="ts">
import {
  computed,
  onBeforeUnmount,
  onMounted,
  reactive,
  ref,
  watch,
} from "vue";
import { ChevronDown, ChevronUp, Plus, Trash2 } from "lucide-vue-next";
import { listChannels, type Channel } from "../../channels/api";
import { listTemplates, type MessageTemplate } from "../../templates/api";
import {
  routeAPI,
  type Route,
  type RouteCondition,
  type RoutePreview,
  type RouteTarget,
} from "../../routes/api";
import { useAuthStore } from "../../stores/auth";
import { confirmAction } from "../../utils/confirm";
import LifecycleBadge from "../../components/LifecycleBadge.vue";

type MatchGroup = "all" | "any" | "none";

interface ConditionDraft {
  field: string;
  op: string;
  value: string;
}

interface MetadataRow {
  id: number;
  key: string;
  value: string;
}

interface MessageDraft {
  title: string;
  content: string;
  level: string;
  source: string;
  route_key: string;
  tags: string;
}

interface RouteDraft {
  id?: string;
  name: string;
  priority: number;
  enabled: boolean;
  stop_on_match: boolean;
  match: Record<MatchGroup, ConditionDraft[]>;
  targets: RouteTarget[];
}

const auth = useAuthStore();
const items = ref<Route[]>([]);
const channels = ref<Channel[]>([]);
const templates = ref<MessageTemplate[]>([]);
const mode = ref<"list" | "edit">("list");
const mobilePane = ref<"rules" | "test">("rules");
const busy = ref(false);
const loading = ref(true);
const previewLoading = ref(false);
const error = ref("");
const previewError = ref("");
const preview = ref<RoutePreview | null>(null);
const draft = ref<RouteDraft>(blankRoute());
const message = reactive<MessageDraft>(blankMessage());
const metadataRows = ref<MetadataRow[]>(metadataRowsFor({ service: "api" }));
let nextMetadataID = metadataRows.value.length + 1;
let previewTimer: ReturnType<typeof globalThis.setTimeout> | undefined;
let previewRequest = 0;
let previewController: globalThis.AbortController | undefined;

const conditionFields = [
  ["route_key", "路由键"],
  ["level", "级别"],
  ["source", "来源"],
  ["title", "标题"],
  ["content", "内容"],
  ["tags", "标签"],
  ["metadata", "元数据字段"],
] as const;
const operations = [
  ["eq", "等于"],
  ["neq", "不等于"],
  ["in", "属于任一值"],
  ["not_in", "不属于任一值"],
  ["contains", "包含"],
  ["prefix", "开头是"],
  ["suffix", "结尾是"],
  ["glob", "通配匹配"],
  ["regex", "正则匹配"],
  ["exists", "字段存在"],
] as const;
const groups: Array<[MatchGroup, string, string]> = [
  ["all", "全部满足", "这一组里的每个条件都必须匹配。"],
  ["any", "任一满足", "存在条件时，其中至少一个条件需要匹配。"],
  ["none", "均不满足", "这一组里的所有条件都不能匹配，可用于排除消息。"],
];
const levels = ["debug", "info", "success", "warning", "error", "critical"];

const routeJSON = computed(() => JSON.stringify(routePayload(), null, 2));
const messageJSON = computed(() => JSON.stringify(messagePayload(), null, 2));
const previewRule = computed(() => preview.value?.rules[0] ?? null);

onMounted(load);
onBeforeUnmount(() => {
  globalThis.clearTimeout(previewTimer);
  previewController?.abort();
});
watch(
  [draft, message, metadataRows],
  () => {
    if (mode.value !== "edit") return;
    globalThis.clearTimeout(previewTimer);
    previewTimer = globalThis.setTimeout(() => void runPreview(), 350);
  },
  { deep: true },
);

function blankRoute(): RouteDraft {
  return {
    name: "新路由",
    priority: 100,
    enabled: true,
    stop_on_match: false,
    match: { all: [], any: [], none: [] },
    targets: [],
  };
}

function blankMessage(): MessageDraft {
  return {
    title: "CPU 使用率过高",
    content: "95%",
    level: "critical",
    source: "monitor",
    route_key: "ops",
    tags: "env:prod",
  };
}

function metadataRowsFor(value: Record<string, unknown>) {
  return Object.entries(flattenMetadata(value)).map(([key, item], index) => ({
    id: index + 1,
    key,
    value: String(item),
  }));
}

function flattenMetadata(value: Record<string, unknown>, prefix = "") {
  const result: Record<string, unknown> = {};
  for (const [key, item] of Object.entries(value)) {
    const path = prefix ? `${prefix}.${key}` : key;
    if (item && typeof item === "object" && !Array.isArray(item)) {
      Object.assign(
        result,
        flattenMetadata(item as Record<string, unknown>, path),
      );
    } else result[path] = item;
  }
  return result;
}

function nestedMetadata() {
  const result: Record<string, unknown> = {};
  for (const row of metadataRows.value) {
    const parts = row.key
      .split(".")
      .map((part) => part.trim())
      .filter(Boolean);
    if (!parts.length) continue;
    let current = result;
    for (const [index, part] of parts.entries()) {
      if (index === parts.length - 1) current[part] = row.value;
      else {
        const child = current[part];
        if (!child || typeof child !== "object" || Array.isArray(child)) {
          current[part] = {};
        }
        current = current[part] as Record<string, unknown>;
      }
    }
  }
  return result;
}

function conditionFromAPI(condition: RouteCondition): ConditionDraft {
  return {
    field: condition.field,
    op: condition.op,
    value: Array.isArray(condition.value)
      ? condition.value.join(", ")
      : (condition.value ?? ""),
  };
}

function conditionPayload(condition: ConditionDraft): RouteCondition {
  const result: RouteCondition = {
    field: condition.field.trim(),
    op: condition.op,
  };
  if (condition.op === "exists") return result;
  result.value = ["in", "not_in"].includes(condition.op)
    ? condition.value
        .split(",")
        .map((item) => item.trim())
        .filter(Boolean)
    : condition.value;
  return result;
}

function routePayload(): Route {
  return {
    ...(draft.value.id ? { id: draft.value.id } : {}),
    name: draft.value.name.trim(),
    priority: Number(draft.value.priority),
    enabled: draft.value.enabled,
    stop_on_match: draft.value.stop_on_match,
    match: {
      all: draft.value.match.all.map(conditionPayload),
      any: draft.value.match.any.map(conditionPayload),
      none: draft.value.match.none.map(conditionPayload),
    },
    targets: draft.value.targets.map((target) => ({ ...target })),
  };
}

function routeTargets(route: Route) {
  return route.targets ?? [];
}

function previewTargets(value: RoutePreview | null) {
  return value?.targets ?? [];
}

function messagePayload() {
  return {
    title: message.title,
    content: message.content,
    level: message.level,
    source: message.source,
    route_key: message.route_key,
    tags: message.tags
      .split(",")
      .map((item) => item.trim())
      .filter(Boolean),
    metadata: nestedMetadata(),
  };
}

async function load() {
  loading.value = true;
  error.value = "";
  try {
    const [routeResult, channelItems, templateItems] = await Promise.all([
      routeAPI.list(auth.csrfToken),
      listChannels(),
      listTemplates(),
    ]);
    items.value = routeResult.items;
    channels.value = channelItems;
    templates.value = templateItems;
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "无法加载路由规则";
  } finally {
    loading.value = false;
  }
}

async function reloadRoutes() {
  try {
    items.value = (await routeAPI.list(auth.csrfToken)).items;
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "无法加载路由规则";
  }
}

function edit(item?: Route) {
  draft.value = item
    ? {
        id: item.id,
        name: item.name,
        priority: item.priority,
        enabled: item.enabled,
        stop_on_match: item.stop_on_match,
        match: {
          all: (item.match.all ?? []).map(conditionFromAPI),
          any: (item.match.any ?? []).map(conditionFromAPI),
          none: (item.match.none ?? []).map(conditionFromAPI),
        },
        targets: routeTargets(item).map((target) => ({ ...target })),
      }
    : blankRoute();
  Object.assign(message, blankMessage());
  metadataRows.value = metadataRowsFor({ service: "api" });
  nextMetadataID = metadataRows.value.length + 1;
  preview.value = null;
  previewError.value = "";
  error.value = "";
  mode.value = "edit";
}

function addCondition(group: MatchGroup) {
  draft.value.match[group].push({ field: "route_key", op: "eq", value: "" });
}

function removeCondition(group: MatchGroup, index: number) {
  draft.value.match[group].splice(index, 1);
}

function addTarget() {
  draft.value.targets.push({
    channel_id: "",
    template_id: "",
    enabled: true,
    delivery_mode: "immediate",
    delivery_priority: 0,
    aggregate_max_items: 100,
    aggregate_overflow: "count_only",
  });
}

function setDeliveryMode(target: RouteTarget) {
  if (target.delivery_mode === "digest") {
    target.aggregate_window_ms ??= 60000;
    target.aggregate_max_items ??= 100;
    target.aggregate_overflow ??= "count_only";
  }
}

function selectedValue(event: unknown) {
  return (event as { target: { value: string } }).target.value;
}

function selectConditionField(condition: ConditionDraft, value: string) {
  condition.field = value === "metadata" ? "metadata." : value;
}

function setMaxAttempts(target: RouteTarget, event: unknown) {
  const value = (event as { target: { value: string } }).target.value;
  if (!value) delete target.max_attempts_override;
  else target.max_attempts_override = Number(value);
}

function removeTarget(index: number) {
  draft.value.targets.splice(index, 1);
}

function addMetadata() {
  metadataRows.value.push({ id: nextMetadataID++, key: "", value: "" });
}

function removeMetadata(id: number) {
  metadataRows.value = metadataRows.value.filter((row) => row.id !== id);
}

function templatesFor(target: RouteTarget) {
  const channel = channels.value.find((item) => item.id === target.channel_id);
  return templates.value.filter(
    (item) =>
      (!channel || item.provider_type === channel.provider_type) &&
      (!item.archived_at || item.id === target.template_id) &&
      (item.enabled || item.id === target.template_id),
  );
}

function channelName(id: string) {
  return channels.value.find((item) => item.id === id)?.name ?? id;
}

function templateName(id: string) {
  return templates.value.find((item) => item.id === id)?.name ?? id;
}

function isMultiValue(operation: string) {
  return operation === "in" || operation === "not_in";
}

function conditionLabel(condition: { field: string; op: string }) {
  const field =
    (condition.field.startsWith("metadata.")
      ? `元数据字段 ${condition.field}`
      : conditionFields.find(([value]) => value === condition.field)?.[1]) ??
    condition.field;
  const operation =
    operations.find(([value]) => value === condition.op)?.[1] ?? condition.op;
  return `${field} ${operation}`;
}

function conditionSummary(condition: RouteCondition) {
  if (condition.op === "exists") return conditionLabel(condition);
  const value = Array.isArray(condition.value)
    ? condition.value.join(", ")
    : condition.value;
  return value
    ? `${conditionLabel(condition)} ${value}`
    : conditionLabel(condition);
}

function hasConditions(route: Route) {
  return groups.some(([group]) => Boolean(route.match[group]?.length));
}

function validate() {
  if (!draft.value.name.trim()) return "请填写路由名称";
  for (const group of groups.map(([key]) => key)) {
    for (const condition of draft.value.match[group]) {
      if (!condition.field.trim()) return "请为每个条件选择字段";
      if (condition.op !== "exists" && !condition.value.trim()) {
        return "请填写每个条件的匹配值";
      }
    }
  }
  for (const target of draft.value.targets) {
    if (!target.channel_id || !target.template_id)
      return "请为每个投递目标选择通道和模板";
    if (
      target.delivery_mode === "digest" &&
      (!target.aggregate_window_ms || !target.aggregate_max_items)
    ) {
      return "请补全摘要投递的窗口和最大条数";
    }
  }
  return "";
}

async function save() {
  const validationError = validate();
  if (validationError) {
    error.value = validationError;
    return;
  }
  busy.value = true;
  error.value = "";
  try {
    const payload = routePayload();
    if (payload.id) await routeAPI.update(auth.csrfToken, payload.id, payload);
    else await routeAPI.create(auth.csrfToken, payload);
    mode.value = "list";
    await reloadRoutes();
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "保存失败";
  } finally {
    busy.value = false;
  }
}

async function remove(item: Route) {
  if (!item.id) return;
  if (
    !(await confirmAction(`删除 ${item.name}？`, {
      title: "删除路由规则",
      confirmButtonText: "删除",
      type: "error",
    }))
  )
    return;
  busy.value = true;
  error.value = "";
  try {
    await routeAPI.remove(auth.csrfToken, item.id);
    await reloadRoutes();
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "删除失败";
  } finally {
    busy.value = false;
  }
}

async function move(index: number, offset: number) {
  const next = index + offset;
  if (next < 0 || next >= items.value.length) return;
  const previousItems = [...items.value];
  const copy = [...items.value];
  [copy[index], copy[next]] = [copy[next]!, copy[index]!];
  items.value = copy;
  busy.value = true;
  error.value = "";
  try {
    await routeAPI.reorder(
      auth.csrfToken,
      copy.map((item) => item.id!).filter(Boolean),
    );
    await reloadRoutes();
  } catch (reason) {
    items.value = previousItems;
    error.value = reason instanceof Error ? reason.message : "排序失败";
  } finally {
    busy.value = false;
  }
}

async function runPreview() {
  previewController?.abort();
  const validationError = validate();
  const requestID = ++previewRequest;
  previewError.value = validationError;
  if (validationError) {
    preview.value = null;
    previewLoading.value = false;
    return;
  }
  const controller = new globalThis.AbortController();
  previewController = controller;
  previewLoading.value = true;
  try {
    const result = await routeAPI.preview(
      auth.csrfToken,
      routePayload(),
      messagePayload(),
      controller.signal,
    );
    if (requestID === previewRequest && !controller.signal.aborted) {
      preview.value = result;
    }
  } catch (reason) {
    if (requestID === previewRequest && !controller.signal.aborted) {
      preview.value = null;
      previewError.value =
        reason instanceof Error ? reason.message : "预览失败";
    }
  } finally {
    if (previewController === controller) previewController = undefined;
    if (requestID === previewRequest) previewLoading.value = false;
  }
}
</script>

<template>
  <section class="channel-workspace route-workspace">
    <header class="workspace-heading">
      <div>
        <h1>
          {{
            mode === "list" ? "路由规则" : draft.id ? "编辑路由" : "新建路由"
          }}
        </h1>
      </div>
      <div class="heading-actions">
        <button v-if="mode === 'edit'" class="secondary" @click="mode = 'list'">
          返回列表
        </button>
        <button v-if="mode === 'list'" class="primary" @click="edit()">
          新建路由
        </button>
      </div>
    </header>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>

    <template v-if="mode === 'list'">
      <div class="channel-list" :aria-busy="loading">
        <p v-if="!loading && !items.length" class="empty-list">暂无路由规则</p>
        <article
          v-for="(item, index) in items"
          :key="item.id"
          :class="[
            'channel-row',
            'route-row',
            'lifecycle-row',
            item.enabled ? 'is-enabled' : 'is-disabled',
          ]"
        >
          <div class="channel-main">
            <div>
              <strong>{{ item.name }}</strong
              ><small
                >优先级 {{ item.priority }} ·
                {{ routeTargets(item).length }} 个目标</small
              >
            </div>
          </div>
          <LifecycleBadge
            :state="item.enabled ? 'enabled' : 'disabled'"
            :label="item.enabled ? '已启用' : '已停用'"
          />
          <div class="row-actions">
            <button
              class="icon-button"
              title="上移"
              aria-label="上移"
              :disabled="busy || index === 0"
              @click="move(index, -1)"
            >
              <ChevronUp />
            </button>
            <button
              class="icon-button"
              title="下移"
              aria-label="下移"
              :disabled="busy || index === items.length - 1"
              @click="move(index, 1)"
            >
              <ChevronDown />
            </button>
            <button class="secondary" :disabled="busy" @click="edit(item)">
              编辑
            </button>
            <button
              class="danger-command"
              :disabled="busy"
              @click="remove(item)"
            >
              删除
            </button>
          </div>
          <div class="route-rule-summary">
            <template v-if="hasConditions(item)">
              <div
                v-for="[group, label] in groups"
                v-show="item.match[group]?.length"
                :key="group"
                class="route-rule-group"
              >
                <strong>{{ label }}</strong>
                <span
                  v-for="(condition, conditionIndex) in item.match[group]"
                  :key="`${group}-${conditionIndex}`"
                  class="route-rule-token"
                  >{{ conditionSummary(condition) }}</span
                >
              </div>
            </template>
            <span v-else class="route-rule-empty">匹配所有消息</span>
          </div>
        </article>
      </div>
    </template>

    <template v-else>
      <div class="route-editor-grid">
        <div class="mobile-pane-switch" aria-label="路由编辑视图">
          <button
            type="button"
            :class="{ active: mobilePane === 'rules' }"
            :aria-pressed="mobilePane === 'rules'"
            @click="mobilePane = 'rules'"
          >
            规则
          </button>
          <button
            type="button"
            :class="{ active: mobilePane === 'test' }"
            :aria-pressed="mobilePane === 'test'"
            @click="mobilePane = 'test'"
          >
            测试
          </button>
        </div>
        <form
          :class="[
            'route-form',
            { 'mobile-pane-hidden': mobilePane !== 'rules' },
          ]"
          @submit.prevent="save"
        >
          <section class="route-step" data-step="1">
            <span class="step-marker" aria-hidden="true">1</span>
            <div class="step-content">
              <header class="step-heading">
                <h2>基本设置</h2>
                <p>设置路由名称、执行顺序和启用状态。</p>
              </header>
              <div class="field-grid">
                <label
                  >路由名称<input v-model="draft.name" maxlength="128"
                /></label>
                <label
                  >优先级<input v-model.number="draft.priority" type="number"
                /></label>
              </div>
              <p class="field-hint">优先级数字越小越先执行。</p>
              <div class="route-switches">
                <label
                  ><input
                    v-model="draft.enabled"
                    type="checkbox"
                  />启用路由</label
                >
                <label
                  ><input
                    v-model="draft.stop_on_match"
                    type="checkbox"
                  />命中后停止</label
                >
              </div>
            </div>
          </section>

          <section class="route-step match-section" data-step="2">
            <span class="step-marker" aria-hidden="true">2</span>
            <div class="step-content">
              <header class="step-heading">
                <h2>匹配条件</h2>
                <p>
                  三组条件共同判断消息是否命中：全部满足 AND 任一满足 AND
                  均不满足。
                </p>
              </header>
              <div
                v-for="[group, title, description] in groups"
                :key="group"
                class="condition-group"
              >
                <header class="condition-group-heading">
                  <div>
                    <h3>{{ title }}</h3>
                    <p>{{ description }}</p>
                  </div>
                  <button
                    type="button"
                    class="icon-button"
                    title="添加条件"
                    aria-label="添加条件"
                    @click="addCondition(group)"
                  >
                    <Plus />
                  </button>
                </header>
                <p v-if="!draft.match[group].length" class="empty-inline">
                  未添加条件
                </p>
                <div
                  v-for="(condition, index) in draft.match[group]"
                  :key="`${group}-${index}`"
                  class="condition-row"
                >
                  <select
                    :value="
                      condition.field.startsWith('metadata.')
                        ? 'metadata'
                        : condition.field
                    "
                    aria-label="条件字段"
                    @change="
                      selectConditionField(condition, selectedValue($event))
                    "
                  >
                    <option
                      v-for="[value, label] in conditionFields"
                      :key="value"
                      :value="value"
                    >
                      {{ label }}
                    </option>
                  </select>
                  <input
                    v-if="condition.field.startsWith('metadata.')"
                    v-model="condition.field"
                    aria-label="元数据字段路径"
                    placeholder="metadata.service.name"
                  />
                  <select v-model="condition.op" aria-label="条件运算符">
                    <option
                      v-for="[value, label] in operations"
                      :key="value"
                      :value="value"
                    >
                      {{ label }}
                    </option>
                  </select>
                  <input
                    v-if="condition.op !== 'exists'"
                    v-model="condition.value"
                    :placeholder="
                      isMultiValue(condition.op) ? '使用逗号分隔' : '匹配值'
                    "
                    :aria-label="
                      isMultiValue(condition.op) ? '多个匹配值' : '匹配值'
                    "
                  />
                  <span v-else class="condition-value-empty">无需匹配值</span>
                  <button
                    type="button"
                    class="icon-button"
                    title="删除条件"
                    aria-label="删除条件"
                    @click="removeCondition(group, index)"
                  >
                    <Trash2 />
                  </button>
                </div>
              </div>
            </div>
          </section>

          <section class="route-step" data-step="3">
            <span class="step-marker" aria-hidden="true">3</span>
            <div class="step-content">
              <header class="step-heading step-heading-action">
                <div>
                  <h2>投递目标</h2>
                  <p>选择路由命中后使用的通知通道和消息模板。</p>
                </div>
                <button
                  type="button"
                  class="icon-button"
                  title="添加投递目标"
                  aria-label="添加投递目标"
                  @click="addTarget"
                >
                  <Plus />
                </button>
              </header>
              <p v-if="!draft.targets.length" class="empty-inline">
                未添加投递目标
              </p>
              <article
                v-for="(target, index) in draft.targets"
                :key="target.id ?? index"
                class="target-editor"
              >
                <header>
                  <strong>目标 {{ index + 1 }}</strong
                  ><button
                    type="button"
                    class="icon-button"
                    title="删除投递目标"
                    aria-label="删除投递目标"
                    @click="removeTarget(index)"
                  >
                    <Trash2 />
                  </button>
                </header>
                <div class="field-grid">
                  <label
                    >通知通道<select v-model="target.channel_id">
                      <option value="">选择通道</option>
                      <option
                        v-for="channel in channels"
                        :key="channel.id"
                        :value="channel.id"
                      >
                        {{ channel.name
                        }}{{ channel.archived_at ? "（已归档）" : "" }}
                      </option>
                    </select></label
                  >
                  <label
                    >消息模板<select v-model="target.template_id">
                      <option value="">选择模板</option>
                      <option
                        v-for="template in templatesFor(target)"
                        :key="template.id"
                        :value="template.id"
                      >
                        {{ template.name }}
                      </option>
                    </select></label
                  >
                  <label
                    >投递方式<select
                      v-model="target.delivery_mode"
                      @change="setDeliveryMode(target)"
                    >
                      <option value="immediate">即时投递</option>
                      <option value="digest">摘要投递</option>
                    </select></label
                  >
                  <label
                    >投递优先级<input
                      v-model.number="target.delivery_priority"
                      type="number"
                  /></label>
                  <label
                    >最大重试次数<input
                      :value="target.max_attempts_override ?? ''"
                      type="number"
                      min="1"
                      @input="setMaxAttempts(target, $event)"
                  /></label>
                </div>
                <div class="route-switches">
                  <label
                    ><input
                      v-model="target.enabled"
                      type="checkbox"
                    />启用目标</label
                  >
                </div>
                <div
                  v-if="target.delivery_mode === 'digest'"
                  class="field-grid digest-fields"
                >
                  <label
                    >聚合窗口（毫秒）<input
                      v-model.number="target.aggregate_window_ms"
                      type="number"
                      min="1000"
                      max="3600000"
                  /></label>
                  <label
                    >最大条数<input
                      v-model.number="target.aggregate_max_items"
                      type="number"
                      min="1"
                      max="1000"
                  /></label>
                  <label
                    >聚合键模板<input
                      v-model="target.aggregate_key_template"
                      :placeholder="'{{ .RouteKey }}'"
                  /></label>
                  <label
                    >溢出策略<select v-model="target.aggregate_overflow">
                      <option value="count_only">仅计数</option>
                      <option value="drop_oldest_sample">丢弃最早样本</option>
                    </select></label
                  >
                </div>
              </article>
            </div>
          </section>
          <footer class="form-actions">
            <button type="submit" class="primary" :disabled="busy">
              {{ busy ? "保存中..." : "保存路由" }}
            </button>
          </footer>
        </form>

        <aside
          :class="[
            'route-preview-pane',
            { 'mobile-pane-hidden': mobilePane !== 'test' },
          ]"
        >
          <header class="test-bench-heading">
            <p>草稿测试台</p>
            <h2>实时验证路由</h2>
            <span>测试内容不会随路由保存。</span>
          </header>
          <section class="route-section test-message-section">
            <header class="section-heading">
              <h2>测试消息</h2>
              <span v-if="previewLoading" class="preview-state">更新中</span>
            </header>
            <div class="field-grid">
              <label>标题<input v-model="message.title" /></label>
              <label
                >级别<select v-model="message.level">
                  <option v-for="level in levels" :key="level" :value="level">
                    {{ level }}
                  </option>
                </select></label
              >
              <label>来源<input v-model="message.source" /></label>
              <label>路由键<input v-model="message.route_key" /></label>
              <label class="full-field"
                >内容<textarea v-model="message.content"></textarea>
              </label>
              <label class="full-field"
                >标签<input v-model="message.tags" placeholder="使用逗号分隔"
              /></label>
            </div>
            <div class="metadata-editor">
              <header class="section-heading">
                <h3>测试消息元数据</h3>
                <button
                  type="button"
                  class="icon-button"
                  title="添加元数据"
                  aria-label="添加元数据"
                  @click="addMetadata"
                >
                  <Plus />
                </button>
              </header>
              <p class="section-help">
                模拟发送方附带的 metadata，可供 metadata.* 条件匹配。
              </p>
              <p v-if="!metadataRows.length" class="empty-inline">
                未添加元数据
              </p>
              <div
                v-for="row in metadataRows"
                :key="row.id"
                class="metadata-row"
              >
                <input
                  v-model="row.key"
                  aria-label="元数据键"
                  placeholder="service.name"
                /><input
                  v-model="row.value"
                  aria-label="元数据值"
                  placeholder="值"
                /><button
                  type="button"
                  class="icon-button"
                  title="删除元数据"
                  aria-label="删除元数据"
                  @click="removeMetadata(row.id)"
                >
                  <Trash2 />
                </button>
              </div>
            </div>
          </section>
          <section class="route-section preview-result" aria-live="polite">
            <header class="section-heading">
              <h2>匹配结果</h2>
              <strong
                :class="previewRule?.matched ? 'match-yes' : 'match-no'"
                >{{ previewRule?.matched ? "已命中" : "未命中" }}</strong
              >
            </header>
            <p v-if="previewError" class="form-error">{{ previewError }}</p>
            <template v-else-if="previewRule">
              <div
                v-for="condition in previewRule.conditions"
                :key="`${condition.field}-${condition.op}`"
                class="preview-condition"
              >
                <span>{{ conditionLabel(condition) }}</span
                ><strong
                  :class="condition.matched ? 'match-yes' : 'match-no'"
                  >{{ condition.matched ? "匹配" : "不匹配" }}</strong
                >
              </div>
              <h3>最终目标</h3>
              <p v-if="!previewTargets(preview).length" class="empty-inline">
                无启用目标
              </p>
              <div
                v-for="target in previewTargets(preview)"
                :key="target.id ?? `${target.channel_id}-${target.template_id}`"
                class="preview-target"
              >
                <strong>{{ channelName(target.channel_id) }}</strong
                ><small
                  >{{ templateName(target.template_id) }} ·
                  {{
                    target.delivery_mode === "digest" ? "摘要投递" : "即时投递"
                  }}</small
                >
              </div>
            </template>
            <p v-else class="empty-inline">正在等待可预览的路由</p>
          </section>
          <details class="route-json">
            <summary>查看 JSON（只读）</summary>
            <h3>路由规则</h3>
            <pre>{{ routeJSON }}</pre>
            <h3>测试消息</h3>
            <pre>{{ messageJSON }}</pre>
          </details>
        </aside>
      </div>
    </template>
  </section>
</template>
