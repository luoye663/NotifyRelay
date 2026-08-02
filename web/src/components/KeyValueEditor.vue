<script setup lang="ts">
import { computed, ref, useAttrs, useId, watch } from "vue";
import { Plus, Trash2 } from "lucide-vue-next";

interface Row {
  id: number;
  key: string;
  value: string;
}

const props = withDefaults(
  defineProps<{ modelValue?: Record<string, string> }>(),
  { modelValue: () => ({}) },
);
defineOptions({ inheritAttrs: false });
const emit = defineEmits<{
  "update:modelValue": [value: Record<string, string>];
}>();
let nextID = 1;
const rows = ref<Row[]>([]);
const attrs = useAttrs();
const generatedId = useId();
const editorId = computed(
  () => (attrs.id as string | undefined) || generatedId,
);
const parentDescription = computed(
  () => attrs["aria-describedby"] as string | undefined,
);
const duplicateKeys = computed(() => {
  const seen = new Set<string>();
  const duplicates = new Set<string>();
  for (const row of rows.value) {
    const key = row.key.trim();
    if (!key) continue;
    if (seen.has(key)) duplicates.add(key);
    seen.add(key);
  }
  return duplicates;
});
const duplicateErrorId = computed(() => `${editorId.value}-duplicate-error`);
const editorInvalid = computed(
  () => duplicateKeys.value.size > 0 || attrs["aria-invalid"] === "true",
);

function describedBy(row: Row) {
  return (
    [
      attrs["aria-describedby"],
      duplicateKeys.value.has(row.key.trim()) && duplicateErrorId.value,
    ]
      .filter(Boolean)
      .join(" ") || undefined
  );
}

watch(
  () => props.modelValue,
  (value) => {
    const current = Object.fromEntries(
      rows.value.filter((row) => row.key).map((row) => [row.key, row.value]),
    );
    if (JSON.stringify(current) === JSON.stringify(value)) return;
    rows.value = Object.entries(value).map(([key, item]) => ({
      id: nextID++,
      key,
      value: item,
    }));
  },
  { immediate: true, deep: true },
);

function update() {
  if (duplicateKeys.value.size) return;
  emit(
    "update:modelValue",
    Object.fromEntries(
      rows.value
        .filter((row) => row.key.trim())
        .map((row) => [row.key, row.value]),
    ),
  );
}
function add() {
  rows.value.push({ id: nextID++, key: "", value: "" });
}
function remove(id: number) {
  rows.value = rows.value.filter((row) => row.id !== id);
  update();
}
</script>

<template>
  <div
    v-bind="$attrs"
    :id="editorId"
    class="key-value-editor"
    role="group"
    :aria-invalid="editorInvalid"
  >
    <div v-for="(row, index) in rows" :key="row.id" class="key-value-row">
      <input
        v-model="row.key"
        :aria-label="`第 ${index + 1} 行键`"
        :aria-invalid="duplicateKeys.has(row.key.trim())"
        :aria-describedby="describedBy(row)"
        placeholder="Header-Name"
        @input="update"
      />
      <input
        v-model="row.value"
        :aria-label="`第 ${index + 1} 行值`"
        :aria-describedby="parentDescription"
        placeholder="值"
        @input="update"
      />
      <button
        type="button"
        :aria-label="`删除第 ${index + 1} 行键值对`"
        :title="`删除第 ${index + 1} 行键值对`"
        @click="remove(row.id)"
      >
        <Trash2 />
      </button>
    </div>
    <small
      v-if="duplicateKeys.size"
      :id="duplicateErrorId"
      class="field-error"
      role="alert"
    >
      键不能重复：{{ Array.from(duplicateKeys).join("、") }}
    </small>
    <button
      type="button"
      class="secondary add-row icon-command"
      aria-label="添加键值对"
      title="添加键值对"
      @click="add"
    >
      <Plus />添加键值对
    </button>
  </div>
</template>
