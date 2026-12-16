import * as React from "react";
import { apiRequest, onUnauthorized } from "@/api/client";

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

export interface LoginConfig {
  turnstile_enabled: boolean;
  turnstile_site_key: string;
}

interface AuthContextValue {
  user: AdminUser | null;
  buildInfo: BuildInfo | null;
  setupAvailable: boolean;
  setupRequiresToken: boolean;
  loginConfig: LoginConfig;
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

export function AuthProvider({ children }: { children: React.ReactNode }) {
  const [user, setUser] = React.useState<AdminUser | null>(null);
  const [buildInfo, setBuildInfo] = React.useState<BuildInfo | null>(null);
  const [setupAvailable, setSetupAvailable] = React.useState(false);
  const [setupRequiresToken, setSetupRequiresToken] = React.useState(false);
  const [loginConfig, setLoginConfig] = React.useState<LoginConfig>({
    turnstile_enabled: false,
    turnstile_site_key: "",
  });
  const [loading, setLoading] = React.useState(true);

  const refreshLoginConfig = React.useCallback(async () => {
    const config = await apiRequest<LoginConfig>("/auth/login-config");
    setLoginConfig(config);
  }, []);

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
        if (!status.available) {
          await Promise.all([
            refreshLoginConfig().catch(() => {}),
            apiRequest<{ user: AdminUser; build_info?: BuildInfo }>("/auth/me")
              .then((current) => {
                if (active) {
                  setUser(current.user);
                  setBuildInfo(current.build_info ?? null);
                }
              })
              .catch(() => {
                if (active) {
                  setUser(null);
                  setBuildInfo(null);
                }
              }),
          ]);
        }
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
  }, [refreshLoginConfig]);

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
    await refreshLoginConfig().catch(() => {});
  }, [refreshLoginConfig]);

  return (
    <AuthContext.Provider
      value={{
        user,
        buildInfo,
        setupAvailable,
        setupRequiresToken,
        loginConfig,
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
