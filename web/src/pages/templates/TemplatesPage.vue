<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import {
  Archive,
  ArrowLeft,
  Copy,
  Eye,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  Trash2,
} from "lucide-vue-next";
import { useRoute, useRouter } from "vue-router";
import { listProviderTypes } from "../../providers/api";
import type { ProviderDefinition } from "../../providers/types";
import { APIError } from "../../api/client";
import {
  analyzeTemplate,
  createTemplate,
  deleteTemplate,
  listTemplates,
  previewTemplate,
  templateAction,
  updateTemplate,
  type MessageTemplate,
  type PreviewResult,
  type TemplateDraft,
  type VariableDefinition,
} from "../../templates/api";
import { confirmAction } from "../../utils/confirm";
import LifecycleBadge from "../../components/LifecycleBadge.vue";
import { useToast } from "../../composables/useToast";

type SampleMessage = {
  id: string;
  title: string;
  content: string;
  content_format: string;
  level: string;
  source: string;
  route_key: string;
  url: string;
  tags: string[];
  metadata: Record<string, unknown>;
  created_at: string;
  scheduled_at: string;
};

type TemplateSource = "custom" | "builtin";

const route = useRoute();
const router = useRouter();

const items = ref<MessageTemplate[]>([]);
const providers = ref<ProviderDefinition[]>([]);
const providerFilter = ref("");
const statusFilter = ref<"active" | "archived" | "all">("active");
const searchText = ref("");
const source = ref<TemplateSource>(
  route.query.source === "builtin" ? "builtin" : "custom",
);
const mode = ref<"list" | "edit" | "builtin-preview">("list");
const mobilePane = ref<"edit" | "preview">("edit");
const editing = ref<MessageTemplate | null>(null);
const loading = ref(true);
const busy = ref(false);
const error = ref("");
const notice = ref("");
const toast = useToast();
watch(notice, (value) => {
  if (value) toast.success(value);
});
const preview = ref<PreviewResult | null>(null);
const previewError = ref("");
const analyzeError = ref("");
const analyzing = ref(false);
const sampleMode = ref<"form" | "json">("form");
const sample = ref<SampleMessage>(defaultSample());
const sampleText = ref(JSON.stringify(sample.value, null, 2));
const customJSONValues = ref<Record<string, string>>({});
const defaultJSONValues = ref<Record<string, string>>({});
const draft = ref<TemplateDraft>(emptyDraft());
let previewTimer: ReturnType<typeof globalThis.setTimeout> | undefined;
let analyzeTimer: ReturnType<typeof globalThis.setTimeout> | undefined;
let analyzeSequence = 0;
let previewSequence = 0;
let analyzeController: globalThis.AbortController | undefined;
let previewController: globalThis.AbortController | undefined;

const providerTypes = computed(() =>
  providers.value.length
    ? providers.value
    : [...new Set(items.value.map((item) => item.provider_type))].map(
        (type) => ({ type, display_name: type }) as ProviderDefinition,
      ),
);
const selectedProvider = computed(() =>
  providers.value.find((item) => item.type === draft.value.provider_type),
);
const supportedFormats = computed(() => {
  if (draft.value.provider_type === "digest") return ["digest"];
  const formats = selectedProvider.value?.supported_formats ?? ["text"];
  if (draft.value.provider_type === "feishu_robot")
    return [...new Set([...formats, "post", "card"])];
  if (draft.value.provider_type === "telegram" && formats.includes("markdown"))
    return [...new Set([...formats, "markdown_v2"])];
  return formats;
});
const isBuiltinPreview = computed(() => mode.value === "builtin-preview");
const isWorkspace = computed(() => mode.value !== "list");
const visibleItems = computed(() => {
  const query = searchText.value.trim().toLocaleLowerCase();
  return items.value.filter((item) => {
    const sourceMatches =
      source.value === "builtin" ? item.is_builtin : !item.is_builtin;
    const statusMatches =
      source.value === "builtin" ||
      statusFilter.value === "all" ||
      (statusFilter.value === "archived"
        ? !!item.archived_at
        : !item.archived_at);
    return (
      sourceMatches &&
      statusMatches &&
      (!providerFilter.value || item.provider_type === providerFilter.value) &&
      (!query ||
        item.name.toLocaleLowerCase().includes(query) ||
        item.provider_type.toLocaleLowerCase().includes(query))
    );
  });
});
const payloadText = computed(() =>
  preview.value ? JSON.stringify(preview.value.payload, null, 2) : "",
);

onMounted(async () => {
  if (route.query.source !== source.value)
    await router.replace({ query: { ...route.query, source: source.value } });
  await load();
});
onBeforeUnmount(() => {
  globalThis.clearTimeout(previewTimer);
  globalThis.clearTimeout(analyzeTimer);
  analyzeController?.abort();
  previewController?.abort();
});
watch(
  () => [
    draft.value.subject_template,
    draft.value.title_template,
    draft.value.body_template,
    JSON.stringify(draft.value.extra_template_fields),
  ],
  scheduleAnalyze,
);
watch(
  draft,
  () => {
    if (mode.value !== "edit") return;
    globalThis.clearTimeout(previewTimer);
    previewTimer = globalThis.setTimeout(() => void runPreview(), 500);
  },
  { deep: true },
);
watch(
  sample,
  () => {
    if (!isWorkspace.value || sampleMode.value !== "form") return;
    globalThis.clearTimeout(previewTimer);
    previewTimer = globalThis.setTimeout(() => void runPreview(), 500);
  },
  { deep: true },
);
watch(sampleText, () => {
  if (!isWorkspace.value || sampleMode.value !== "json") return;
  globalThis.clearTimeout(previewTimer);
  previewTimer = globalThis.setTimeout(() => void runPreview(), 500);
});
watch(
  () => route.query.source,
  (value) => {
    source.value = value === "builtin" ? "builtin" : "custom";
  },
);

function defaultSample(): SampleMessage {
  return {
    id: "preview-message",
    title: "数据库延迟过高",
    content: "p95 延迟超过 800ms",
    content_format: "text",
    level: "warning",
    source: "monitoring",
    route_key: "ops",
    url: "https://example.invalid/incidents/42",
    tags: ["env:prod", "service:api"],
    metadata: { server: { name: "api-01" } },
    created_at: "2026-08-01T00:00:00Z",
    scheduled_at: "2026-08-01T00:00:00Z",
  };
}
function emptyDraft(providerType = "fake"): TemplateDraft {
  return {
    name: "",
    provider_type: providerType,
    format: "text",
    subject_template: "",
    title_template: "{{ .Title }}",
    body_template: "{{ .Content }}",
    extra_template_fields: {},
    variable_definitions: [],
    enabled: true,
  };
}
function providerName(type: string) {
  return (
    providers.value.find((item) => item.type === type)?.display_name ?? type
  );
}
function formatName(format: string) {
  const names: Record<string, string> = {
    text: "纯文本",
    html: "HTML",
    markdown: "Markdown",
    markdown_v2: "MarkdownV2",
    json: "JSON",
    post: "飞书富文本",
    card: "飞书卡片",
    digest: "摘要",
  };
  return names[format] ?? format;
}
async function load() {
  loading.value = true;
  error.value = "";
  try {
    [providers.value, items.value] = await Promise.all([
      listProviderTypes(),
      listTemplates(),
    ]);
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "无法加载模板";
  } finally {
    loading.value = false;
  }
}
async function reloadTemplates() {
  try {
    items.value = await listTemplates();
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "无法加载模板";
  }
}
function populateDraft(item?: MessageTemplate) {
  editing.value = item ?? null;
  const defaultProvider = providers.value[0]?.type ?? "fake";
  draft.value = item
    ? {
        name: item.name,
        provider_type: item.provider_type,
        format: item.format,
        subject_template: item.subject_template,
        title_template: item.title_template,
        body_template: item.body_template,
        extra_template_fields: { ...item.extra_template_fields },
        variable_definitions: item.variable_definitions.map((value) => ({
          ...value,
        })),
        enabled: item.enabled,
      }
    : emptyDraft(defaultProvider);
  if (!item) providerChanged();
  sample.value = defaultSample();
  customJSONValues.value = {};
  defaultJSONValues.value = {};
  initializeVariableValues();
  preview.value = null;
  previewError.value = "";
  analyzeError.value = "";
  error.value = "";
  notice.value = "";
  sampleMode.value = "form";
}
function edit(item?: MessageTemplate) {
  populateDraft(item);
  mode.value = "edit";
  scheduleAnalyze();
}
function previewBuiltin(item: MessageTemplate) {
  populateDraft(item);
  mode.value = "builtin-preview";
  void runPreview();
}
function backToList() {
  mode.value = "list";
  editing.value = null;
  error.value = "";
  previewError.value = "";
}
async function setSource(next: TemplateSource) {
  source.value = next;
  await router.replace({ query: { ...route.query, source: next } });
}
function providerChanged() {
  const next = supportedFormats.value[0];
  if (next && !supportedFormats.value.includes(draft.value.format))
    draft.value.format = next;
}
async function save() {
  if (!draft.value.name.trim() || !draft.value.body_template) {
    error.value = "名称和正文模板不能为空";
    return;
  }
  if (analyzeError.value) {
    error.value = "请先修正模板变量或语法错误";
    return;
  }
  try {
    normalizeDefaults();
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "默认值不合法";
    return;
  }
  busy.value = true;
  error.value = "";
  try {
    if (editing.value) await updateTemplate(editing.value.id, draft.value);
    else await createTemplate(draft.value);
    notice.value = editing.value ? "模板已更新" : "模板已创建";
    mode.value = "list";
    await reloadTemplates();
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "保存失败";
  } finally {
    busy.value = false;
  }
}
async function action(item: MessageTemplate, name: "clone" | "archive") {
  if (
    name === "archive" &&
    !(await confirmAction(
      `归档“${item.name}”？该模板将停止参与新的消息投递。`,
      {
        title: "归档模板",
        confirmButtonText: "归档",
        type: "warning",
      },
    ))
  )
    return;
  busy.value = true;
  error.value = "";
  try {
    const result = await templateAction(item.id, name);
    notice.value = name === "clone" ? "模板已克隆，可编辑副本" : "模板已归档";
    if (name === "archive") statusFilter.value = "archived";
    await reloadTemplates();
    if (name === "clone" && "id" in result) {
      await setSource("custom");
      edit(result);
    }
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "操作失败";
  } finally {
    busy.value = false;
  }
}
async function remove(item: MessageTemplate) {
  if (!item.can_delete) return;
  if (
    !(await confirmAction(
      `永久删除“${item.name}”？此操作不可恢复，审计记录仍会保留。`,
      {
        title: "永久删除模板",
        confirmButtonText: "永久删除",
        type: "error",
      },
    ))
  )
    return;
  busy.value = true;
  error.value = "";
  try {
    await deleteTemplate(item.id);
    notice.value = "模板已永久删除";
    await reloadTemplates();
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "删除失败";
  } finally {
    busy.value = false;
  }
}
function scheduleAnalyze() {
  if (mode.value !== "edit") return;
  analyzing.value = true;
  globalThis.clearTimeout(analyzeTimer);
  analyzeTimer = globalThis.setTimeout(() => void runAnalyze(), 250);
}
async function runAnalyze() {
  analyzeController?.abort();
  const controller = new globalThis.AbortController();
  analyzeController = controller;
  const sequence = ++analyzeSequence;
  analyzing.value = true;
  analyzeError.value = "";
  try {
    const result = await analyzeTemplate(draft.value, controller.signal);
    if (sequence !== analyzeSequence || controller.signal.aborted) return;
    const current = new Map(
      draft.value.variable_definitions.map((value) => [value.name, value]),
    );
    draft.value.variable_definitions = result.variables.map(
      (name) =>
        current.get(name) ?? {
          name,
          type: "text",
          required: true,
          has_default: false,
        },
    );
    initializeVariableValues();
  } catch (reason) {
    if (sequence !== analyzeSequence || controller.signal.aborted) return;
    analyzeError.value =
      reason instanceof APIError && reason.status === 405
        ? "当前后端尚未加载模板变量接口，请重启 NotifyRelay 后端"
        : reason instanceof Error
          ? reason.message
          : "无法分析模板变量";
    preview.value = null;
    previewError.value = "";
  } finally {
    if (analyzeController === controller) analyzeController = undefined;
    if (sequence === analyzeSequence) analyzing.value = false;
  }
}
function zeroValue(type: VariableDefinition["type"]): unknown {
  if (type === "number") return 0;
  if (type === "boolean") return false;
  if (type === "json") return null;
  return "";
}
function initializeVariableValues() {
  for (const definition of draft.value.variable_definitions) {
    if (!(definition.name in sample.value.metadata))
      sample.value.metadata[definition.name] = definition.has_default
        ? definition.default
        : zeroValue(definition.type);
    if (definition.type === "json") {
      customJSONValues.value[definition.name] = JSON.stringify(
        sample.value.metadata[definition.name],
        null,
        2,
      );
      defaultJSONValues.value[definition.name] = JSON.stringify(
        definition.default ?? null,
        null,
        2,
      );
    }
  }
}
function variableTypeChanged(definition: VariableDefinition) {
  const value = zeroValue(definition.type);
  sample.value.metadata[definition.name] = value;
  definition.default = value;
  if (definition.type === "json") {
    customJSONValues.value[definition.name] = "null";
    defaultJSONValues.value[definition.name] = "null";
  }
}
function defaultToggled(definition: VariableDefinition) {
  if (!definition.has_default) {
    delete definition.default;
    return;
  }
  definition.default = zeroValue(definition.type);
  if (definition.type === "json")
    defaultJSONValues.value[definition.name] = "null";
}
function normalizeDefaults() {
  for (const definition of draft.value.variable_definitions) {
    if (definition.type === "json") {
      sample.value.metadata[definition.name] = JSON.parse(
        customJSONValues.value[definition.name] || "null",
      ) as unknown;
      if (definition.has_default)
        definition.default = JSON.parse(
          defaultJSONValues.value[definition.name] || "null",
        ) as unknown;
    }
    if (!definition.has_default) delete definition.default;
  }
}
function switchSampleMode(next: "form" | "json") {
  if (next === sampleMode.value) return;
  if (next === "json") {
    try {
      normalizeDefaults();
      sampleText.value = JSON.stringify(sample.value, null, 2);
      previewError.value = "";
    } catch {
      previewError.value = "自定义 JSON 变量的值不合法";
      return;
    }
  } else {
    try {
      sample.value = parseSampleJSON();
      initializeVariableValues();
      previewError.value = "";
    } catch (reason) {
      previewError.value =
        reason instanceof Error ? reason.message : "示例消息 JSON 不合法";
      return;
    }
  }
  sampleMode.value = next;
}
function parseSampleJSON(): SampleMessage {
  const value = JSON.parse(sampleText.value) as SampleMessage;
  if (!value || typeof value !== "object" || Array.isArray(value))
    throw new Error("示例消息必须是 JSON 对象");
  if (!value.metadata || typeof value.metadata !== "object")
    value.metadata = {};
  return value;
}
async function runPreview() {
  if (analyzing.value || analyzeError.value) return;
  previewController?.abort();
  const controller = new globalThis.AbortController();
  previewController = controller;
  const sequence = ++previewSequence;
  previewError.value = "";
  try {
    let message = sample.value;
    if (sampleMode.value === "json") message = parseSampleJSON();
    else normalizeDefaults();
    const result = await previewTemplate(
      draft.value.provider_type,
      draft.value,
      message as unknown as Record<string, unknown>,
      controller.signal,
    );
    if (sequence === previewSequence && !controller.signal.aborted) {
      preview.value = result;
    }
  } catch (reason) {
    if (sequence === previewSequence && !controller.signal.aborted) {
      preview.value = null;
      previewError.value =
        reason instanceof Error ? reason.message : "预览失败";
    }
  } finally {
    if (previewController === controller) previewController = undefined;
  }
}
async function refreshPreview() {
  globalThis.clearTimeout(analyzeTimer);
  await runAnalyze();
  if (!analyzeError.value) await runPreview();
}
</script>

<template>
  <section class="channel-workspace template-workspace">
    <header class="workspace-heading template-page-heading">
      <div>
        <p class="eyebrow">消息编排</p>
        <h1>
          {{
            mode === "list"
              ? "消息模板"
              : mode === "builtin-preview"
                ? "预览内置模板"
                : editing
                  ? "编辑模板"
                  : "新建模板"
          }}
        </h1>
        <p class="subtle">
          {{
            mode === "list"
              ? "管理通知内容、格式和运行时变量。"
              : mode === "builtin-preview"
                ? "查看系统提供的模板，并使用示例消息验证最终输出。"
                : "配置模板内容，并使用示例消息验证最终输出。"
          }}
        </p>
      </div>
      <div class="heading-actions">
        <button
          v-if="mode !== 'list'"
          class="secondary icon-command"
          @click="backToList"
        >
          <ArrowLeft />返回列表
        </button>
        <button
          v-if="mode === 'edit'"
          class="primary"
          :disabled="busy"
          @click="save"
        >
          {{ busy ? "保存中..." : "保存模板" }}
        </button>
        <button
          v-if="mode === 'builtin-preview' && editing"
          class="primary icon-command"
          :disabled="busy"
          @click="action(editing, 'clone')"
        >
          <Copy />克隆并编辑
        </button>
        <button
          v-if="mode === 'list'"
          class="primary icon-command"
          @click="edit()"
        >
          <Plus />新建模板
        </button>
      </div>
    </header>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    <p v-if="notice" class="validation-success" role="status">{{ notice }}</p>

    <template v-if="mode === 'list'">
      <nav class="template-source-tabs" aria-label="模板来源">
        <button
          :class="{ active: source === 'custom' }"
          :aria-current="source === 'custom' ? 'page' : undefined"
          @click="setSource('custom')"
        >
          自定义模板
          <span>{{ items.filter((item) => !item.is_builtin).length }}</span>
        </button>
        <button
          :class="{ active: source === 'builtin' }"
          :aria-current="source === 'builtin' ? 'page' : undefined"
          @click="setSource('builtin')"
        >
          内置模板
          <span>{{ items.filter((item) => item.is_builtin).length }}</span>
        </button>
      </nav>
      <div
        :class="[
          'template-toolbar',
          { 'template-toolbar-builtin': source === 'builtin' },
        ]"
      >
        <label class="template-search"
          ><span class="sr-only">搜索模板</span><Search /><input
            v-model="searchText"
            placeholder="搜索模板名称或提供方"
        /></label>
        <label
          ><span>提供方</span
          ><select v-model="providerFilter">
            <option value="">全部提供方</option>
            <option
              v-for="provider in providerTypes"
              :key="provider.type"
              :value="provider.type"
            >
              {{ provider.display_name }}
            </option>
          </select></label
        >
        <div
          v-if="source === 'custom'"
          class="template-status-tabs"
          aria-label="模板状态"
        >
          <button
            :class="{ active: statusFilter === 'active' }"
            @click="statusFilter = 'active'"
          >
            当前
          </button>
          <button
            :class="{ active: statusFilter === 'archived' }"
            @click="statusFilter = 'archived'"
          >
            已归档
          </button>
          <button
            :class="{ active: statusFilter === 'all' }"
            @click="statusFilter = 'all'"
          >
            全部
          </button>
        </div>
      </div>
      <div class="template-table" :aria-busy="loading || busy">
        <div class="template-table-head" aria-hidden="true">
          <span>模板</span><span>类型</span><span>状态</span><span>引用</span
          ><span>操作</span>
        </div>
        <article
          v-for="item in visibleItems"
          :key="item.id"
          :class="[
            'template-table-row',
            'template-row',
            'lifecycle-row',
            item.archived_at
              ? 'is-archived'
              : item.enabled
                ? 'is-enabled'
                : 'is-disabled',
          ]"
        >
          <div class="template-identity">
            <strong>{{ item.name }}</strong
            ><small>v{{ item.version }} · {{ formatName(item.format) }}</small>
          </div>
          <div>
            <span class="provider-label">{{
              providerName(item.provider_type)
            }}</span
            ><small>{{ item.provider_type }}</small>
          </div>
          <LifecycleBadge
            :state="
              item.archived_at
                ? 'archived'
                : item.enabled
                  ? 'enabled'
                  : 'disabled'
            "
            :label="
              item.archived_at ? '已归档' : item.enabled ? '已启用' : '已停用'
            "
          />
          <span class="template-reference">{{ item.reference_count }}</span>
          <div class="template-icon-actions">
            <button
              v-if="item.is_builtin"
              class="icon-button"
              title="预览模板"
              aria-label="预览模板"
              :disabled="busy"
              @click="previewBuiltin(item)"
            >
              <Eye />
            </button>
            <button
              v-if="!item.is_builtin && !item.archived_at"
              class="icon-button"
              title="编辑模板"
              aria-label="编辑模板"
              :disabled="busy"
              @click="edit(item)"
            >
              <Pencil />
            </button>
            <button
              class="icon-button"
              title="克隆模板"
              aria-label="克隆模板"
              :disabled="busy || !!item.archived_at"
              @click="action(item, 'clone')"
            >
              <Copy />
            </button>
            <button
              v-if="!item.is_builtin && !item.archived_at"
              class="icon-button"
              title="归档模板"
              aria-label="归档模板"
              :disabled="busy"
              @click="action(item, 'archive')"
            >
              <Archive />
            </button>
            <button
              v-if="!item.is_builtin && item.archived_at"
              class="icon-button danger-icon"
              :title="
                item.can_delete
                  ? '永久删除模板'
                  : `存在 ${item.deletion_reference_count} 条路由或历史引用，无法永久删除`
              "
              aria-label="永久删除模板"
              :disabled="busy || !item.can_delete"
              @click="remove(item)"
            >
              <Trash2 />
            </button>
          </div>
        </article>
        <p v-if="!loading && visibleItems.length === 0" class="empty-list">
          {{
            source === "custom" && !searchText && !providerFilter
              ? "还没有自定义模板，可新建模板或从内置模板克隆。"
              : "没有符合条件的模板"
          }}
        </p>
      </div>
    </template>

    <div v-else class="template-editor">
      <div class="mobile-pane-switch" aria-label="模板编辑视图">
        <button
          type="button"
          :class="{ active: mobilePane === 'edit' }"
          :aria-pressed="mobilePane === 'edit'"
          @click="mobilePane = 'edit'"
        >
          {{ isBuiltinPreview ? "模板" : "编辑" }}
        </button>
        <button
          type="button"
          :class="{ active: mobilePane === 'preview' }"
          :aria-pressed="mobilePane === 'preview'"
          @click="mobilePane = 'preview'"
        >
          预览
        </button>
      </div>
      <main
        :class="[
          'template-fields',
          { 'mobile-pane-hidden': mobilePane !== 'edit' },
        ]"
      >
        <section class="template-form-section">
          <header>
            <h2>基本信息</h2>
            <p>提供方和格式决定模板最终生成的消息结构。</p>
          </header>
          <div class="template-form-grid">
            <label
              >模板名称<input
                v-model="draft.name"
                :readonly="isBuiltinPreview"
                maxlength="128"
                placeholder="例如：生产环境延迟告警"
            /></label>
            <label
              >服务提供方<select
                v-model="draft.provider_type"
                :disabled="!!editing || isBuiltinPreview"
                @change="providerChanged"
              >
                <option
                  v-for="provider in providerTypes"
                  :key="provider.type"
                  :value="provider.type"
                >
                  {{ provider.display_name }}
                </option>
              </select></label
            >
            <label
              >消息格式<select
                v-model="draft.format"
                :disabled="!!editing || isBuiltinPreview"
              >
                <option
                  v-for="format in supportedFormats"
                  :key="format"
                  :value="format"
                >
                  {{ formatName(format) }}
                </option>
              </select></label
            >
            <label class="template-enabled"
              ><span>启用状态</span
              ><span class="switch-control"
                ><input
                  v-model="draft.enabled"
                  :disabled="isBuiltinPreview"
                  type="checkbox" /><span></span></span
              ><small>{{
                draft.enabled ? "保存后可用于投递" : "暂不用于投递"
              }}</small></label
            >
          </div>
        </section>

        <section class="template-form-section">
          <header>
            <h2>模板内容</h2>
            <p>使用 Go Template 语法组合消息字段和自定义变量。</p>
          </header>
          <div class="template-content-fields">
            <label
              >主题模板 <small>主要用于邮件主题，可留空</small
              ><input
                v-model="draft.subject_template"
                :readonly="isBuiltinPreview"
                class="code-input"
                placeholder="{{ .Title }}"
            /></label>
            <label
              >标题模板 <small>支持标题的平台会使用此内容</small
              ><input
                v-model="draft.title_template"
                :readonly="isBuiltinPreview"
                class="code-input"
                placeholder="{{ .Title }}"
            /></label>
            <label
              >正文模板<textarea
                v-model="draft.body_template"
                :readonly="isBuiltinPreview"
                class="code-input template-body"
                spellcheck="false"
              ></textarea>
            </label>
          </div>
        </section>

        <section class="template-form-section variable-section">
          <header>
            <h2>自定义变量</h2>
            <p>
              在模板中输入
              <code v-text="'{{ .Content1 }}'"></code> 后，这里会自动生成配置。
            </p>
          </header>
          <p v-if="analyzeError" class="form-error" role="alert">
            {{ analyzeError }}
          </p>
          <p
            v-else-if="draft.variable_definitions.length === 0"
            class="variable-empty"
          >
            当前模板只使用内置变量。
          </p>
          <div v-else class="variable-list">
            <article
              v-for="definition in draft.variable_definitions"
              :key="definition.name"
              class="variable-row"
            >
              <div class="variable-name">
                <code>.{{ definition.name }}</code
                ><small>metadata.{{ definition.name }}</small>
              </div>
              <label
                >类型<select
                  v-model="definition.type"
                  :disabled="isBuiltinPreview"
                  @change="variableTypeChanged(definition)"
                >
                  <option value="text">文本</option>
                  <option value="number">数字</option>
                  <option value="boolean">布尔值</option>
                  <option value="json">JSON</option>
                </select></label
              >
              <label class="compact-check"
                ><input
                  v-model="definition.required"
                  :disabled="isBuiltinPreview"
                  type="checkbox"
                />必填</label
              >
              <label class="compact-check"
                ><input
                  v-model="definition.has_default"
                  :disabled="isBuiltinPreview"
                  type="checkbox"
                  @change="defaultToggled(definition)"
                />默认值</label
              >
              <label v-if="definition.has_default" class="variable-default"
                ><span>缺失时使用</span
                ><textarea
                  v-if="definition.type === 'json'"
                  v-model="defaultJSONValues[definition.name]"
                  :readonly="isBuiltinPreview"
                  class="code-input"
                ></textarea
                ><select
                  v-else-if="definition.type === 'boolean'"
                  v-model="definition.default"
                  :disabled="isBuiltinPreview"
                >
                  <option :value="true">true</option>
                  <option :value="false">false</option></select
                ><input
                  v-else-if="definition.type === 'number'"
                  v-model.number="definition.default"
                  :readonly="isBuiltinPreview"
                  type="number" /><input
                  v-else
                  v-model="definition.default"
                  :readonly="isBuiltinPreview"
              /></label>
            </article>
          </div>
        </section>
      </main>

      <aside
        :class="[
          'preview-pane',
          { 'mobile-pane-hidden': mobilePane !== 'preview' },
        ]"
      >
        <header class="preview-heading">
          <div>
            <h2>实时预览</h2>
            <small v-if="preview"
              >{{ preview.character_length }} 字符 ·
              {{ preview.byte_length }} 字节</small
            >
          </div>
          <button
            class="icon-button"
            title="刷新预览"
            aria-label="刷新预览"
            @click="refreshPreview"
          >
            <RefreshCw />
          </button>
        </header>
        <details class="variable-guide">
          <summary>模板变量与示例</summary>
          <div>
            <p>
              <code>.Title</code> 标题 · <code>.Content</code> 正文 ·
              <code>.Level</code> 级别 · <code>.Source</code> 来源 ·
              <code>.RouteKey</code> 路由键 · <code>.URL</code> 链接
            </p>
            <p>
              自定义变量 <code>.Content1</code> 严格读取
              <code>metadata.Content1</code>。JSON 模板中请使用
              <code v-text="'{{ json .Content1 }}'"></code>。
            </p>
          </div>
        </details>
        <section class="sample-editor">
          <div class="sample-editor-heading">
            <h3>示例消息</h3>
            <div class="sample-tabs">
              <button
                :class="{ active: sampleMode === 'form' }"
                @click="switchSampleMode('form')"
              >
                表单</button
              ><button
                :class="{ active: sampleMode === 'json' }"
                @click="switchSampleMode('json')"
              >
                JSON
              </button>
            </div>
          </div>
          <div v-if="sampleMode === 'form'" class="sample-form">
            <label
              >消息标题 <small>.Title</small><input v-model="sample.title"
            /></label>
            <label
              >消息正文 <small>.Content</small
              ><textarea v-model="sample.content"></textarea>
            </label>
            <div class="sample-pair">
              <label
                >级别 <small>.Level</small
                ><select v-model="sample.level">
                  <option
                    v-for="level in [
                      'debug',
                      'info',
                      'success',
                      'warning',
                      'error',
                      'critical',
                    ]"
                    :key="level"
                  >
                    {{ level }}
                  </option>
                </select></label
              ><label
                >来源 <small>.Source</small><input v-model="sample.source"
              /></label>
            </div>
            <label
              >路由键 <small>.RouteKey</small><input v-model="sample.route_key"
            /></label>
            <div
              v-if="draft.variable_definitions.length"
              class="custom-sample-fields"
            >
              <h4>自定义变量</h4>
              <label
                v-for="definition in draft.variable_definitions"
                :key="definition.name"
                ><span
                  >{{ definition.name }}
                  <small>metadata.{{ definition.name }}</small></span
                ><textarea
                  v-if="definition.type === 'json'"
                  v-model="customJSONValues[definition.name]"
                  class="code-input"
                ></textarea
                ><span
                  v-else-if="definition.type === 'boolean'"
                  class="boolean-value"
                  ><input
                    v-model="sample.metadata[definition.name]"
                    type="checkbox"
                  /><span>{{
                    sample.metadata[definition.name] ? "true" : "false"
                  }}</span></span
                ><input
                  v-else-if="definition.type === 'number'"
                  v-model.number="sample.metadata[definition.name]"
                  type="number" /><input
                  v-else
                  v-model="sample.metadata[definition.name]"
              /></label>
            </div>
          </div>
          <label v-else class="sample-json"
            ><span class="sr-only">示例消息 JSON</span
            ><textarea
              v-model="sampleText"
              class="code-input sample-data"
              spellcheck="false"
            ></textarea>
          </label>
        </section>
        <p v-if="previewError" class="form-error" role="alert">
          {{ previewError }}
        </p>
        <p v-if="preview?.warning" class="preview-warning">
          {{ preview.warning }}
        </p>
        <section class="preview-output">
          <h3>输出结果</h3>
          <pre v-if="preview" class="payload-preview">{{ payloadText }}</pre>
          <p v-else class="preview-empty">填写示例消息后将在这里显示输出。</p>
        </section>
      </aside>
    </div>
  </section>
</template>
