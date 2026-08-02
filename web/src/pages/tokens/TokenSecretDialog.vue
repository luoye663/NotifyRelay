<script setup lang="ts">
import { computed, ref } from "vue";
import { Check, Copy, KeyRound } from "lucide-vue-next";

const props = defineProps<{ secret: string }>();
const emit = defineEmits<{ close: [] }>();
const copied = ref(false);
const saved = ref(false);
const visible = ref(true);
const copyLabel = computed(() => (copied.value ? "已复制" : "复制令牌"));

async function copySecret() {
  await globalThis.navigator.clipboard.writeText(props.secret);
  copied.value = true;
}

function beforeClose(done: () => void) {
  if (saved.value) done();
}
</script>

<template>
  <el-dialog
    v-model="visible"
    class="token-secret-dialog"
    width="620px"
    align-center
    :close-on-click-modal="false"
    :close-on-press-escape="saved"
    :show-close="false"
    :before-close="beforeClose"
    @closed="emit('close')"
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
    <button class="primary" :disabled="!saved" @click="visible = false">
      关闭
    </button>
  </el-dialog>
</template>
