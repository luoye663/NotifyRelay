<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import DynamicForm from "../../components/DynamicForm.vue";
import { listProviderTypes } from "../../providers/api";
import type { ProviderDefinition } from "../../providers/types";

const providers = ref<ProviderDefinition[]>([]);
const selectedType = ref("");
const config = ref<Record<string, unknown>>({});
const loading = ref(true);
const error = ref("");
const valid = ref<boolean | null>(null);
const form = ref<InstanceType<typeof DynamicForm>>();
const selected = computed(() =>
  providers.value.find((item) => item.type === selectedType.value),
);

onMounted(async () => {
  try {
    providers.value = await listProviderTypes();
  } catch (reason) {
    error.value =
      reason instanceof Error ? reason.message : "无法加载 Provider 类型";
  } finally {
    loading.value = false;
  }
});
function selectProvider() {
  config.value = {};
  valid.value = null;
}
function validate() {
  valid.value = form.value?.validate() ?? false;
}
</script>

<template>
  <section class="channel-workspace">
    <header class="workspace-heading">
      <div>
        <p class="eyebrow">CHANNELS</p>
        <h1>新建通道</h1>
      </div>
      <span v-if="selected" class="schema-version"
        >Schema v{{ selected.schema_version }}</span
      >
    </header>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    <label class="provider-picker">
      Provider
      <select
        v-model="selectedType"
        :disabled="loading"
        @change="selectProvider"
      >
        <option value="">
          {{ loading ? "正在加载..." : "选择 Provider" }}
        </option>
        <option v-for="item in providers" :key="item.type" :value="item.type">
          {{ item.display_name }}
        </option>
      </select>
      <small v-if="selected">{{ selected.description }}</small>
    </label>
    <template v-if="selected">
      <DynamicForm ref="form" v-model="config" :schema="selected.form" />
      <footer class="form-actions">
        <p v-if="valid === true" class="validation-success" role="status">
          配置格式有效
        </p>
        <p v-else-if="valid === false" class="field-error" role="alert">
          请修正表单中的错误
        </p>
        <button type="button" class="primary" @click="validate">
          校验配置
        </button>
      </footer>
    </template>
  </section>
</template>
