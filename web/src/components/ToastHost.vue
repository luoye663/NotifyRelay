<script setup lang="ts">
import { CheckCircle2, Info, X, XCircle } from "lucide-vue-next";
import { useToast } from "../composables/useToast";

const { items, dismiss } = useToast();
</script>

<template>
  <div class="toast-host" aria-live="polite" aria-atomic="false">
    <TransitionGroup name="toast-slide">
      <div
        v-for="item in items"
        :key="item.id"
        :class="['toast-item', `is-${item.kind}`]"
        role="status"
      >
        <CheckCircle2 v-if="item.kind === 'success'" class="toast-icon" />
        <XCircle v-else-if="item.kind === 'error'" class="toast-icon" />
        <Info v-else class="toast-icon" />
        <span class="toast-text">{{ item.message }}</span>
        <button
          type="button"
          class="toast-close"
          aria-label="关闭通知"
          @click="dismiss(item.id)"
        >
          <X />
        </button>
      </div>
    </TransitionGroup>
  </div>
</template>
