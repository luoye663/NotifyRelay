<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import { Check, Copy, KeyRound } from "lucide-vue-next";

const props = defineProps<{ secret: string }>();
const emit = defineEmits<{ close: [] }>();
const copied = ref(false);
const saved = ref(false);
const copyLabel = computed(() => (copied.value ? "已复制" : "复制令牌"));

async function copySecret() {
  await globalThis.navigator.clipboard.writeText(props.secret);
  copied.value = true;
}

function onKeydown(event: { key: string }) {
  if (event.key === "Escape" && saved.value) emit("close");
}

onMounted(() => globalThis.document.addEventListener("keydown", onKeydown));
onBeforeUnmount(() =>
  globalThis.document.removeEventListener("keydown", onKeydown),
);
</script>

<template>
  <Teleport to="body">
    <div class="dialog-backdrop secret-backdrop">
      <section
        class="token-secret-dialog"
        role="dialog"
        aria-modal="true"
        aria-label="一次性 API Token"
      >
        <div class="secret-icon"><KeyRound /></div>
        <div>
          <p class="eyebrow">创建成功</p>
          <h2 id="token-secret-title">API 令牌仅显示一次</h2>
          <p class="secret-warning">
            关闭后无法再次查看。请立即保存到密码管理器或安全的密钥存储中。
          </p>
        </div>
        <div class="secret-value">
          <code>{{ secret }}</code>
          <button
            type="button"
            class="secondary copy-button"
            :aria-label="copyLabel"
            @click="copySecret"
          >
            <Check v-if="copied" /><Copy v-else />{{ copyLabel }}
          </button>
        </div>
        <label class="check-row secret-confirmation">
          <input v-model="saved" type="checkbox" />我已安全保存此令牌
        </label>
        <button class="primary" :disabled="!saved" @click="emit('close')">
          关闭
        </button>
      </section>
    </div>
  </Teleport>
</template>
