import { useLocale, tr } from "@/i18n";
import * as React from "react";

export type ThemeMode = "system" | "light" | "dark";

const STORAGE_KEY = "notifyrelay.theme";

interface ThemeContextValue {
  mode: ThemeMode;
  resolvedTheme: "light" | "dark";
  label: string;
  setMode: (next: ThemeMode) => void;
  cycleMode: () => void;
}

const ThemeContext = React.createContext<ThemeContextValue | null>(null);

function readStoredMode(): ThemeMode {
  try {
    const raw = window.localStorage?.getItem(STORAGE_KEY);
    if (raw === "light" || raw === "dark" || raw === "system") return raw;
  } catch {
    // ignore storage errors
  }
  return "system";
}

function readSystemDark(): boolean {
  try {
    return window.matchMedia?.("(prefers-color-scheme: dark)").matches ?? false;
  } catch {
    return false;
  }
}

export function ThemeProvider({ children }: { children: React.ReactNode }) {
  useLocale();
  const [mode, setModeState] = React.useState<ThemeMode>(readStoredMode);
  const [systemDark, setSystemDark] = React.useState<boolean>(readSystemDark);

  const resolvedTheme: "light" | "dark" =
    mode === "system" ? (systemDark ? "dark" : "light") : mode;

  React.useEffect(() => {
    const mq = window.matchMedia?.("(prefers-color-scheme: dark)");
    if (!mq) return;
    const onChange = (event: MediaQueryListEvent) =>
      setSystemDark(event.matches);
    mq.addEventListener?.("change", onChange);
    return () => mq.removeEventListener?.("change", onChange);
  }, []);

  React.useEffect(() => {
    const root = document.documentElement;
    root.classList.toggle("dark", resolvedTheme === "dark");
    root.dataset.theme = resolvedTheme;
    root.style.colorScheme = resolvedTheme;
    const meta = document.querySelector<HTMLMetaElement>(
      'meta[name="theme-color"]',
    );
    if (meta) {
      meta.content = resolvedTheme === "dark" ? "#090a0d" : "#f5f6f8";
    }
  }, [resolvedTheme]);

  const setMode = React.useCallback((next: ThemeMode) => {
    setModeState(next);
    try {
      window.localStorage?.setItem(STORAGE_KEY, next);
    } catch {
      // ignore storage errors
    }
  }, []);

  const cycleMode = React.useCallback(() => {
    const order: readonly ThemeMode[] = ["light", "dark", "system"];
    setMode(order[(order.indexOf(mode) + 1) % order.length]!);
  }, [mode, setMode]);

  const label =
    mode === "light"
      ? tr("common.lightThemeSwitchToDark")
      : mode === "dark"
        ? tr("common.darkThemeFollowSystem")
        : tr("common.systemThemeSwitchToLight");

  return (
    <ThemeContext.Provider
      value={{ mode, resolvedTheme, label, setMode, cycleMode }}
    >
      {children}
    </ThemeContext.Provider>
  );
}

export function useTheme() {
  const ctx = React.useContext(ThemeContext);
  if (!ctx) throw new Error("useTheme must be used inside ThemeProvider");
  return ctx;
}
