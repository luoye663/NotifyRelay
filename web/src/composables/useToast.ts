import { ref } from "vue";

export type ToastKind = "success" | "error" | "info";

export interface ToastItem {
  id: number;
  kind: ToastKind;
  message: string;
}

const items = ref<ToastItem[]>([]);
let sequence = 0;

function dismiss(id: number) {
  items.value = items.value.filter((item) => item.id !== id);
}

function push(message: string, kind: ToastKind = "info", durationMs = 3600) {
  const text = message.trim();
  if (!text) return;
  const id = ++sequence;
  items.value = [...items.value.slice(-3), { id, kind, message: text }];
  if (durationMs > 0) {
    globalThis.setTimeout(() => dismiss(id), durationMs);
  }
}

export function useToast() {
  return {
    items,
    dismiss,
    push,
    success: (message: string, durationMs = 3600) =>
      push(message, "success", durationMs),
    error: (message: string, durationMs = 5000) =>
      push(message, "error", durationMs),
    info: (message: string, durationMs = 3600) =>
      push(message, "info", durationMs),
  };
}
