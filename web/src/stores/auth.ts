import { defineStore } from "pinia";
import { ref } from "vue";

export interface AdminUser {
  id: string;
  username: string;
}

interface Envelope<T> {
  data: T;
  request_id: string;
}

interface ErrorEnvelope {
  error?: { message?: string };
  request_id?: string;
}

export class APIError extends Error {
  readonly requestID: string;

  constructor(message: string, requestID: string) {
    super(requestID ? `${message} (Request ID: ${requestID})` : message);
    this.requestID = requestID;
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(`/api/admin/v1${path}`, {
    credentials: "same-origin",
    ...init,
    headers: { "Content-Type": "application/json", ...init?.headers },
  });
  const body = (await response.json()) as Envelope<T> & ErrorEnvelope;
  if (!response.ok) {
    throw new APIError(
      body.error?.message ?? "请求失败",
      body.request_id ?? "",
    );
  }
  return body.data;
}

function csrfFromCookie() {
  const prefix = "notifyrelay_csrf=";
  const value = document.cookie
    .split("; ")
    .find((item) => item.startsWith(prefix));
  return value ? decodeURIComponent(value.slice(prefix.length)) : "";
}

export const useAuthStore = defineStore("auth", () => {
  const user = ref<AdminUser | null>(null);
  const csrfToken = ref("");
  const setupAvailable = ref(false);
  const setupRequiresToken = ref(false);
  const loading = ref(true);

  async function initialize() {
    loading.value = true;
    try {
      const status = await request<{
        available: boolean;
        requires_token: boolean;
      }>("/setup/status");
      setupAvailable.value = status.available;
      setupRequiresToken.value = status.requires_token;
      if (!status.available) {
        try {
          const current = await request<{ user: AdminUser }>("/auth/me");
          user.value = current.user;
          csrfToken.value = csrfFromCookie();
        } catch {
          user.value = null;
        }
      }
    } finally {
      loading.value = false;
    }
  }

  async function setup(username: string, password: string, setupToken: string) {
    const result = await request<{ user: AdminUser; csrf_token: string }>(
      "/setup",
      {
        method: "POST",
        body: JSON.stringify({ username, password, setupToken }),
      },
    );
    user.value = result.user;
    csrfToken.value = result.csrf_token;
    setupAvailable.value = false;
  }

  async function login(username: string, password: string) {
    const result = await request<{ user: AdminUser; csrf_token: string }>(
      "/auth/login",
      {
        method: "POST",
        body: JSON.stringify({ username, password }),
      },
    );
    user.value = result.user;
    csrfToken.value = result.csrf_token;
  }

  async function logout() {
    await request("/auth/logout", {
      method: "POST",
      headers: { "X-CSRF-Token": csrfToken.value },
      body: "{}",
    });
    user.value = null;
    csrfToken.value = "";
  }

  return {
    user,
    csrfToken,
    setupAvailable,
    setupRequiresToken,
    loading,
    initialize,
    setup,
    login,
    logout,
  };
});
