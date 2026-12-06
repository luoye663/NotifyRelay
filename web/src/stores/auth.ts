import { defineStore } from "pinia";
import { ref } from "vue";
import { apiRequest, onUnauthorized } from "../api/client";

export interface AdminUser {
  id: string;
  username: string;
}

export const useAuthStore = defineStore("auth", () => {
  const user = ref<AdminUser | null>(null);
  const csrfToken = ref("");
  const setupAvailable = ref(false);
  const setupRequiresToken = ref(false);
  const loginConfig = ref({ turnstile_enabled: false, turnstile_site_key: "" });
  const loading = ref(true);
  onUnauthorized(() => {
    user.value = null;
    csrfToken.value = "";
  });

  async function refreshLoginConfig() {
    loginConfig.value = await apiRequest<{
      turnstile_enabled: boolean;
      turnstile_site_key: string;
    }>("/auth/login-config");
  }

  async function initialize() {
    loading.value = true;
    try {
      const status = await apiRequest<{
        available: boolean;
        requires_token: boolean;
      }>("/setup/status");
      setupAvailable.value = status.available;
      setupRequiresToken.value = status.requires_token;
      if (!status.available) {
        await Promise.all([
          refreshLoginConfig(),
          apiRequest<{ user: AdminUser }>("/auth/me")
            .then((current) => {
              user.value = current.user;
              csrfToken.value = "cookie";
            })
            .catch(() => {
              user.value = null;
            }),
        ]);
      }
    } finally {
      loading.value = false;
    }
  }

  async function setup(username: string, password: string, setupToken: string) {
    const result = await apiRequest<{ user: AdminUser; csrf_token: string }>(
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

  async function login(
    username: string,
    password: string,
    turnstileToken = "",
  ) {
    const result = await apiRequest<{ user: AdminUser; csrf_token: string }>(
      "/auth/login",
      {
        method: "POST",
        body: JSON.stringify({
          username,
          password,
          turnstile_token: turnstileToken,
        }),
      },
    );
    user.value = result.user;
    csrfToken.value = result.csrf_token;
  }

  async function logout() {
    await apiRequest("/auth/logout", {
      method: "POST",
      body: "{}",
    });
    user.value = null;
    csrfToken.value = "";
    await refreshLoginConfig();
  }

  return {
    user,
    csrfToken,
    setupAvailable,
    setupRequiresToken,
    loginConfig,
    loading,
    initialize,
    setup,
    login,
    logout,
    refreshLoginConfig,
  };
});
