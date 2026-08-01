<script setup lang="ts">
import { onMounted, ref } from "vue";
import { digestAPI, type DigestDashboard } from "../../digests/api";

const data = ref<DigestDashboard | null>(null);
onMounted(async () => {
  try {
    data.value = await digestAPI.dashboard();
  } catch {
    data.value = null;
  }
});
</script>

<template>
  <div class="digest-dashboard" aria-label="摘要压缩数据">
    <div>
      <strong>{{ data?.raw_item_count ?? 0 }}</strong
      ><span>原始摘要消息</span>
    </div>
    <div>
      <strong>{{ data?.output_deliveries ?? 0 }}</strong
      ><span>摘要投递</span>
    </div>
    <div>
      <strong>{{ (data?.compression_ratio ?? 0).toFixed(1) }}:1</strong
      ><span>压缩比</span>
    </div>
  </div>
</template>
