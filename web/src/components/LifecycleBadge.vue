<script setup lang="ts">
import {
  Archive,
  Ban,
  CheckCircle2,
  Clock3,
  PauseCircle,
} from "lucide-vue-next";
import { computed } from "vue";

type LifecycleState =
  "enabled" | "disabled" | "archived" | "expired" | "revoked";

const props = defineProps<{
  state: LifecycleState;
  label: string;
}>();

const icon = computed(() => {
  switch (props.state) {
    case "enabled":
      return CheckCircle2;
    case "disabled":
      return PauseCircle;
    case "archived":
      return Archive;
    case "expired":
      return Clock3;
    case "revoked":
      return Ban;
  }
  return CheckCircle2;
});
</script>

<template>
  <span :class="['lifecycle-badge', `is-${state}`]">
    <component :is="icon" aria-hidden="true" />
    <span>{{ label }}</span>
  </span>
</template>

<style scoped>
.lifecycle-badge {
  width: fit-content;
  display: inline-flex;
  align-items: center;
  justify-self: start;
  gap: 5px;
  padding: 4px 7px;
  border: 1px solid var(--nr-line-strong);
  border-radius: 3px;
  color: var(--nr-ink-soft);
  background: var(--nr-surface-raised);
  font-family: var(--nr-mono);
  font-size: 11px;
  font-weight: 650;
  line-height: 1.3;
  white-space: nowrap;
}

.lifecycle-badge svg {
  width: 13px;
  height: 13px;
  flex: 0 0 13px;
  stroke-width: 2.2;
}

.lifecycle-badge.is-enabled {
  border-color: #8db9a8;
  color: #216b53;
  background: #edf6f1;
}

.lifecycle-badge.is-disabled,
.lifecycle-badge.is-expired {
  border-color: #d8ba83;
  color: #775717;
  background: #fff8e9;
}

.lifecycle-badge.is-archived {
  border-color: #b8c4bd;
  color: #5d6963;
  background: #eef2ef;
}

.lifecycle-badge.is-revoked {
  border-color: #d5a39c;
  color: #96382d;
  background: #fff1ef;
}
</style>
