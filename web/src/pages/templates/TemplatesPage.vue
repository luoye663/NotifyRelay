<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import {
  createTemplate,
  listTemplates,
  previewTemplate,
  templateAction,
  updateTemplate,
  type MessageTemplate,
  type PreviewResult,
  type TemplateDraft,
} from "../../templates/api";

const items = ref<MessageTemplate[]>([]);
const filter = ref(
  new globalThis.URLSearchParams(globalThis.location.search).get("provider") ??
    "",
);
watch(filter, (value) => {
  const query = new globalThis.URLSearchParams(globalThis.location.search);
  if (value) query.set("provider", value);
  else query.delete("provider");
  globalThis.history.replaceState(
    null,
    "",
    `${globalThis.location.pathname}${query.size ? `?${query}` : ""}`,
  );
});
const mode = ref<"list" | "edit">("list");
const editing = ref<MessageTemplate | null>(null);
const busy = ref(false);
const error = ref("");
const notice = ref("");
const preview = ref<PreviewResult | null>(null);
const previewError = ref("");
const sampleText = ref(JSON.stringify(defaultSample(), null, 2));
const draft = ref<TemplateDraft>(emptyDraft());
let previewTimer: ReturnType<typeof globalThis.setTimeout> | undefined;

const providerTypes = computed(() =>
  [...new Set(items.value.map((item) => item.provider_type))].sort(),
);
const visibleItems = computed(() =>
  items.value.filter(
    (item) => !filter.value || item.provider_type === filter.value,
  ),
);
const payloadText = computed(() =>
  preview.value ? JSON.stringify(preview.value.payload, null, 2) : "",
);

onMounted(load);
onBeforeUnmount(() => globalThis.clearTimeout(previewTimer));
watch(
  [draft, sampleText],
  () => {
    if (mode.value !== "edit") return;
    globalThis.clearTimeout(previewTimer);
    previewTimer = globalThis.setTimeout(() => void runPreview(), 350);
  },
  { deep: true },
);

function defaultSample() {
  return {
    id: "preview-message",
    title: "Database latency high",
    content: "p95 latency exceeded 800ms",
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
function emptyDraft(): TemplateDraft {
  return {
    name: "",
    provider_type: "fake",
    format: "text",
    subject_template: "",
    title_template: "{{ .Title }}",
    body_template: "{{ .Content }}",
    extra_template_fields: {},
    enabled: true,
  };
}
async function load() {
  busy.value = true;
  try {
    items.value = await listTemplates();
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "无法加载模板";
  } finally {
    busy.value = false;
  }
}
function edit(item?: MessageTemplate) {
  editing.value = item ?? null;
  draft.value = item
    ? {
        name: item.name,
        provider_type: item.provider_type,
        format: item.format,
        subject_template: item.subject_template,
        title_template: item.title_template,
        body_template: item.body_template,
        extra_template_fields: { ...item.extra_template_fields },
        enabled: item.enabled,
      }
    : emptyDraft();
  preview.value = null;
  previewError.value = "";
  error.value = "";
  mode.value = "edit";
}
async function save() {
  if (!draft.value.name.trim() || !draft.value.body_template) {
    error.value = "名称和正文模板不能为空";
    return;
  }
  busy.value = true;
  error.value = "";
  try {
    if (editing.value) await updateTemplate(editing.value.id, draft.value);
    else await createTemplate(draft.value);
    notice.value = editing.value ? "模板已更新" : "模板已创建";
    mode.value = "list";
    await load();
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "保存失败";
  } finally {
    busy.value = false;
  }
}
async function action(item: MessageTemplate, name: "clone" | "archive") {
  if (name === "archive" && !globalThis.confirm(`归档“${item.name}”？`)) return;
  busy.value = true;
  error.value = "";
  try {
    const result = await templateAction(item.id, name);
    notice.value = name === "clone" ? "模板已克隆，可编辑副本" : "模板已归档";
    await load();
    if (name === "clone" && "id" in result) edit(result);
  } catch (reason) {
    error.value = reason instanceof Error ? reason.message : "操作失败";
  } finally {
    busy.value = false;
  }
}
async function runPreview() {
  previewError.value = "";
  try {
    const sample = JSON.parse(sampleText.value) as Record<string, unknown>;
    preview.value = await previewTemplate(
      draft.value.provider_type,
      draft.value,
      sample,
    );
  } catch (reason) {
    preview.value = null;
    previewError.value = reason instanceof Error ? reason.message : "预览失败";
  }
}
</script>

<template>
  <section class="channel-workspace template-workspace">
    <header class="workspace-heading">
      <div>
        <p class="eyebrow">TEMPLATES</p>
        <h1>
          {{ mode === "list" ? "消息模板" : editing ? "编辑模板" : "新建模板" }}
        </h1>
      </div>
      <div class="heading-actions">
        <button v-if="mode === 'edit'" class="secondary" @click="mode = 'list'">
          返回列表
        </button>
        <button v-else class="secondary" @click="$router.push('/')">
          返回控制台
        </button>
        <button v-if="mode === 'list'" class="primary" @click="edit()">
          新建模板
        </button>
      </div>
    </header>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    <p v-if="notice" class="validation-success" role="status">{{ notice }}</p>

    <template v-if="mode === 'list'">
      <label class="template-filter"
        >Provider<select v-model="filter">
          <option value="">全部</option>
          <option v-for="type in providerTypes" :key="type" :value="type">
            {{ type }}
          </option>
        </select></label
      >
      <div class="channel-list" :aria-busy="busy">
        <article
          v-for="item in visibleItems"
          :key="item.id"
          class="channel-row template-row"
        >
          <div class="channel-main">
            <div>
              <strong>{{ item.name }}</strong
              ><small
                >{{ item.provider_type }} · {{ item.format }} · v{{
                  item.version
                }}
                · 引用 {{ item.reference_count }}</small
              >
            </div>
          </div>
          <span :class="['channel-state', { archived: item.archived_at }]">{{
            item.archived_at ? "已归档" : item.is_builtin ? "内置" : "可编辑"
          }}</span>
          <div class="row-actions">
            <button
              v-if="!item.is_builtin"
              class="secondary"
              :disabled="busy || !!item.archived_at"
              @click="edit(item)"
            >
              编辑
            </button>
            <button
              class="secondary"
              :disabled="busy"
              @click="action(item, 'clone')"
            >
              克隆
            </button>
            <button
              v-if="!item.is_builtin"
              class="danger-command"
              :disabled="busy || !!item.archived_at"
              @click="action(item, 'archive')"
            >
              归档
            </button>
          </div>
        </article>
      </div>
    </template>

    <div v-else class="template-editor">
      <section class="template-fields">
        <div class="channel-basics">
          <label>模板名称<input v-model="draft.name" maxlength="128" /></label>
          <label
            >Provider<select
              v-model="draft.provider_type"
              :disabled="!!editing"
            >
              <option v-for="type in providerTypes" :key="type" :value="type">
                {{ type }}
              </option>
              <option value="fake">fake</option>
            </select></label
          >
        </div>
        <label
          >格式<select v-model="draft.format" :disabled="!!editing">
            <option
              v-for="format in [
                'text',
                'html',
                'markdown',
                'markdown_v2',
                'json',
                'post',
                'card',
                'digest',
              ]"
              :key="format"
              :value="format"
            >
              {{ format }}
            </option>
          </select></label
        >
        <label
          >主题模板<input v-model="draft.subject_template" class="code-input"
        /></label>
        <label
          >标题模板<input v-model="draft.title_template" class="code-input"
        /></label>
        <label
          >正文模板<textarea
            v-model="draft.body_template"
            class="code-input template-body"
          ></textarea>
        </label>
        <label class="enabled-control"
          ><input v-model="draft.enabled" type="checkbox" />启用模板</label
        >
        <footer class="form-actions">
          <button class="primary" :disabled="busy" @click="save">
            {{ busy ? "保存中..." : "保存模板" }}
          </button>
        </footer>
      </section>
      <section class="preview-pane">
        <header>
          <div>
            <h2>预览</h2>
            <small v-if="preview"
              >{{ preview.character_length }} 字符 ·
              {{ preview.byte_length }} 字节</small
            >
          </div>
          <button class="secondary" @click="runPreview">刷新预览</button>
        </header>
        <label
          >示例消息<textarea
            v-model="sampleText"
            class="code-input sample-data"
          ></textarea>
        </label>
        <p v-if="previewError" class="form-error" role="alert">
          {{ previewError }}
        </p>
        <p v-if="preview?.warning" class="preview-warning">
          {{ preview.warning }}
        </p>
        <pre v-if="preview" class="payload-preview">{{ payloadText }}</pre>
      </section>
    </div>
  </section>
</template>
