<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";

type WidgetID = string | number;
interface TurnstileAPI {
  render(element: HTMLElement, options: Record<string, unknown>): WidgetID;
  reset(widget?: WidgetID): void;
  remove(widget: WidgetID): void;
}

declare global {
  interface Window {
    turnstile?: TurnstileAPI;
  }
}

const emit = defineEmits<{
  submit: [username: string, password: string, token: string];
}>();
const props = withDefaults(
  defineProps<{
    busy: boolean;
    error: string;
    turnstileEnabled?: boolean;
    turnstileSiteKey?: string;
  }>(),
  { turnstileEnabled: false, turnstileSiteKey: "" },
);

const username = ref("");
const password = ref("");
const turnstileToken = ref("");
const turnstileError = ref("");
const container = ref<HTMLElement>();
let widget: WidgetID | undefined;
let scriptPromise: Promise<TurnstileAPI> | undefined;

function loadTurnstile(): Promise<TurnstileAPI> {
  if (window.turnstile) return Promise.resolve(window.turnstile);
  if (scriptPromise) return scriptPromise;
  scriptPromise = new Promise((resolve, reject) => {
    const existing = document.querySelector<HTMLScriptElement>(
      'script[data-notifyrelay-turnstile="true"]',
    );
    const script = existing ?? document.createElement("script");
    script.dataset.notifyrelayTurnstile = "true";
    script.src =
      "https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit";
    script.async = true;
    script.defer = true;
    script.addEventListener("load", () =>
      window.turnstile
        ? resolve(window.turnstile)
        : reject(new Error("Turnstile API unavailable")),
    );
    script.addEventListener("error", () => reject(new Error("load failed")));
    if (!existing) document.head.appendChild(script);
  });
  return scriptPromise;
}

async function renderTurnstile() {
  if (!props.turnstileEnabled || !container.value || widget !== undefined)
    return;
  turnstileError.value = "";
  try {
    const api = await loadTurnstile();
    if (!container.value) return;
    widget = api.render(container.value, {
      sitekey: props.turnstileSiteKey,
      action: "login",
      theme: "auto",
      size: "flexible",
      callback: (token: string) => {
        turnstileToken.value = token;
        turnstileError.value = "";
      },
      "expired-callback": resetTurnstile,
      "error-callback": () => {
        turnstileError.value = "人机验证加载失败，请重试";
        resetTurnstile();
      },
    });
  } catch {
    turnstileError.value = "无法加载人机验证，请检查网络后重试";
  }
}

function resetTurnstile() {
  turnstileToken.value = "";
  if (widget !== undefined && window.turnstile) window.turnstile.reset(widget);
}

async function retryTurnstile() {
  turnstileError.value = "";
  turnstileToken.value = "";
  if (widget !== undefined && window.turnstile) {
    window.turnstile.reset(widget);
    return;
  }
  document
    .querySelector<HTMLScriptElement>(
      'script[data-notifyrelay-turnstile="true"]',
    )
    ?.remove();
  scriptPromise = undefined;
  await renderTurnstile();
}

watch(
  () => props.error,
  (value, previous) => {
    if (value && value !== previous && props.turnstileEnabled) resetTurnstile();
  },
);
watch(
  () => props.turnstileEnabled,
  async () => {
    await nextTick();
    await renderTurnstile();
  },
);
onMounted(renderTurnstile);
onBeforeUnmount(() => {
  if (widget !== undefined && window.turnstile) window.turnstile.remove(widget);
});
</script>

<template>
  <form
    class="auth-form"
    :aria-busy="busy"
    :aria-describedby="error ? 'login-submit-error' : undefined"
    @submit.prevent="emit('submit', username, password, turnstileToken)"
  >
    <header>
      <p class="eyebrow">管理控制台</p>
      <h1>登录 NotifyRelay</h1>
      <p class="subtle">使用管理员账户继续。</p>
    </header>
    <p v-if="error" id="login-submit-error" class="form-error" role="alert">
      {{ error }}
    </p>
    <label>
      用户名
      <input
        v-model.trim="username"
        name="username"
        autocomplete="username"
        required
        maxlength="128"
      />
    </label>
    <label>
      密码
      <input
        v-model="password"
        name="password"
        type="password"
        autocomplete="current-password"
        required
        minlength="12"
        maxlength="128"
      />
    </label>
    <div v-if="turnstileEnabled" class="turnstile-field">
      <div ref="container" class="turnstile-widget"></div>
      <p v-if="turnstileError" class="field-error" role="alert">
        {{ turnstileError }}
      </p>
      <button
        v-if="turnstileError"
        type="button"
        class="turnstile-retry"
        @click="retryTurnstile"
      >
        重新加载验证
      </button>
    </div>
    <button
      type="submit"
      :disabled="busy || (turnstileEnabled && !turnstileToken)"
    >
      {{ busy ? "正在登录..." : "登录" }}
    </button>
  </form>
</template>
