import * as React from "react";
import { apiRequest, onUnauthorized } from "@/api/client";
import type { SiteSettings } from "@/api/management";

export interface AdminUser {
  id: string;
  username: string;
}

export interface BuildInfo {
  version: string;
  commit: string;
  build_time: string;
  go_version: string;
  sqlite_version: string;
}

export interface LoginConfig extends SiteSettings {
  turnstile_enabled: boolean;
  turnstile_site_key: string;
}

interface AuthContextValue {
  user: AdminUser | null;
  buildInfo: BuildInfo | null;
  setupAvailable: boolean;
  setupRequiresToken: boolean;
  loginConfig: LoginConfig;
  siteTitle: string;
  updateSite: (site: SiteSettings) => void;
  loading: boolean;
  setup: (
    username: string,
    password: string,
    setupToken: string,
  ) => Promise<void>;
  login: (
    username: string,
    password: string,
    turnstileToken?: string,
  ) => Promise<void>;
  logout: () => Promise<void>;
}

const AuthContext = React.createContext<AuthContextValue | null>(null);

function loadLoginConfig() {
  return apiRequest<LoginConfig>("/auth/login-config").catch(() => null);
}

export function AuthProvider({ children }: { children: React.ReactNode }) {
  const [user, setUser] = React.useState<AdminUser | null>(null);
  const [buildInfo, setBuildInfo] = React.useState<BuildInfo | null>(null);
  const [setupAvailable, setSetupAvailable] = React.useState(false);
  const [setupRequiresToken, setSetupRequiresToken] = React.useState(false);
  // 先沿用服务端渲染的自定义文案，避免请求期间或请求失败时闪回默认品牌。
  const [loginConfig, setLoginConfig] = React.useState<LoginConfig>(() => ({
    site_title: document.querySelector("title[data-custom]")?.textContent ?? "",
    site_description:
      document.querySelector<HTMLMetaElement>(
        'meta[name="description"][data-custom]',
      )?.content ?? "",
    turnstile_enabled: false,
    turnstile_site_key: "",
  }));
  const [loading, setLoading] = React.useState(true);

  const updateSite = React.useCallback(
    ({ site_title, site_description }: SiteSettings) => {
      setLoginConfig((current) => ({
        ...current,
        site_title,
        site_description,
      }));
    },
    [],
  );

  React.useEffect(() => {
    onUnauthorized(() => {
      setUser(null);
      setBuildInfo(null);
    });
    return () => onUnauthorized(undefined);
  }, []);

  React.useEffect(() => {
    let active = true;
    async function init() {
      setLoading(true);
      try {
        const status = await apiRequest<{
          available: boolean;
          requires_token: boolean;
        }>("/setup/status");
        if (!active) return;
        setSetupAvailable(status.available);
        setSetupRequiresToken(status.requires_token);
        const [config, current] = await Promise.all([
          loadLoginConfig(),
          status.available
            ? null
            : apiRequest<{ user: AdminUser; build_info?: BuildInfo }>(
                "/auth/me",
              ).catch(() => null),
        ]);
        if (!active) return;
        if (config) setLoginConfig(config);
        setUser(current?.user ?? null);
        setBuildInfo(current?.build_info ?? null);
      } catch {
        // leave unauthenticated
      } finally {
        if (active) setLoading(false);
      }
    }
    void init();
    return () => {
      active = false;
    };
  }, []);

  const setup = React.useCallback(
    async (username: string, password: string, setupToken: string) => {
      const result = await apiRequest<{
        user: AdminUser;
        csrf_token: string;
        build_info?: BuildInfo;
      }>("/setup", {
        method: "POST",
        body: JSON.stringify({ username, password, setupToken }),
      });
      setUser(result.user);
      setBuildInfo(result.build_info ?? null);
      setSetupAvailable(false);
    },
    [],
  );

  const login = React.useCallback(
    async (username: string, password: string, turnstileToken = "") => {
      const result = await apiRequest<{
        user: AdminUser;
        csrf_token: string;
        build_info?: BuildInfo;
      }>("/auth/login", {
        method: "POST",
        body: JSON.stringify({
          username,
          password,
          turnstile_token: turnstileToken,
        }),
      });
      setUser(result.user);
      setBuildInfo(result.build_info ?? null);
    },
    [],
  );

  const logout = React.useCallback(async () => {
    await apiRequest("/auth/logout", {
      method: "POST",
      body: "{}",
    });
    setUser(null);
    setBuildInfo(null);
    const config = await loadLoginConfig();
    if (config) setLoginConfig(config);
  }, []);

  return (
    <AuthContext.Provider
      value={{
        user,
        buildInfo,
        setupAvailable,
        setupRequiresToken,
        loginConfig,
        siteTitle: loginConfig.site_title || "NotifyRelay",
        updateSite,
        loading,
        setup,
        login,
        logout,
      }}
    >
      {children}
    </AuthContext.Provider>
  );
}

export function useAuth() {
  const ctx = React.useContext(AuthContext);
  if (!ctx) throw new Error("useAuth must be used inside AuthProvider");
  return ctx;
}
