<script setup lang="ts">
import { ref, watch } from "vue";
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
const emit = defineEmits<{
  "update:modelValue": [value: Record<string, string>];
}>();
let nextID = 1;
const rows = ref<Row[]>([]);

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
  <div class="key-value-editor">
    <div v-for="row in rows" :key="row.id" class="key-value-row">
      <input
        v-model="row.key"
        aria-label="键"
        placeholder="Header-Name"
        @input="update"
      />
      <input
        v-model="row.value"
        aria-label="值"
        placeholder="值"
        @input="update"
      />
      <button
        type="button"
        aria-label="删除键值对"
        title="删除键值对"
        @click="remove(row.id)"
      >
        <Trash2 />
      </button>
    </div>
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
