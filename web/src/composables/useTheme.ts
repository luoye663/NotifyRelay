import { computed, ref } from "vue";

export type ThemeMode = "system" | "light" | "dark";

const STORAGE_KEY = "notifyrelay.theme";
const mode = ref<ThemeMode>(readStoredMode());
const systemDark = ref(readSystemDark());
let initialized = false;

function readStoredMode(): ThemeMode {
  try {
    const raw = globalThis.localStorage?.getItem(STORAGE_KEY);
    if (raw === "light" || raw === "dark" || raw === "system") return raw;
  } catch {
    // Ignore storage access errors in restricted environments.
  }
  return "system";
}

function readSystemDark(): boolean {
  try {
    return (
      globalThis.matchMedia?.("(prefers-color-scheme: dark)").matches ?? false
    );
  } catch {
    return false;
  }
}

const resolvedTheme = computed<"light" | "dark">(() =>
  mode.value === "system" ? (systemDark.value ? "dark" : "light") : mode.value,
);

function applyTheme() {
  const root = globalThis.document?.documentElement;
  if (!root) return;
  const resolved = resolvedTheme.value;
  root.dataset.theme = resolved;
  root.style.colorScheme = resolved;
  const meta = globalThis.document?.querySelector<HTMLMetaElement>(
    'meta[name="theme-color"]',
  );
  if (meta) {
    meta.content = resolved === "dark" ? "#0f1512" : "#17201c";
  }
}

export function initTheme() {
  if (!initialized) {
    initialized = true;
    try {
      const mq = globalThis.matchMedia?.("(prefers-color-scheme: dark)");
      mq?.addEventListener?.("change", (event) => {
        systemDark.value = event.matches;
        applyTheme();
      });
    } catch {
      // Ignore matchMedia errors in test environments.
    }
  }
  applyTheme();
}

export function useTheme() {
  initTheme();

  function setMode(next: ThemeMode) {
    mode.value = next;
    try {
      globalThis.localStorage?.setItem(STORAGE_KEY, next);
    } catch {
      // Ignore storage access errors.
    }
    applyTheme();
  }

  function cycleMode() {
    const order: readonly ThemeMode[] = ["light", "dark", "system"];
    const index = order.indexOf(mode.value);
    setMode(order[(index + 1) % order.length]!);
  }

  const label = computed(() => {
    if (mode.value === "light") return "浅色主题（点击切换深色）";
    if (mode.value === "dark") return "深色主题（点击跟随系统）";
    return "跟随系统主题（点击切换浅色）";
  });

  return {
    mode,
    resolvedTheme,
    label,
    setMode,
    cycleMode,
  };
}
