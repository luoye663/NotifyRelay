import * as React from "react";
import { NavLink, Outlet, useLocation } from "react-router";
import {
  Activity,
  ArchiveX,
  Boxes,
  FileClock,
  FileText,
  Gauge,
  Loader2,
  LogOut,
  Menu,
  MessageSquareText,
  Monitor,
  Moon,
  PanelLeftClose,
  PanelLeftOpen,
  Route,
  Send,
  Settings,
  ShieldCheck,
  Sun,
  X,
  type LucideIcon,
} from "lucide-react";
import { useAuth, type BuildInfo } from "@/contexts/auth";
import { useTheme } from "@/contexts/theme";
import { useLoadingIndicator } from "@/hooks/use-loading-indicator";
import { RouteErrorBoundary } from "@/components/shared/route-error-boundary";
import { Button } from "@/components/ui/button";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip";
import { formatDate } from "@/lib/format";
import { cn } from "@/lib/utils";

interface NavItem {
  to: string;
  label: string;
  icon: LucideIcon;
  darkAccent: string;
  darkBar: string;
  end?: boolean;
}

interface NavGroup {
  label: string;
  items: NavItem[];
}

const NAV_GROUPS: NavGroup[] = [
  {
    label: "工作台",
    items: [
      {
        to: "/",
        label: "概览",
        icon: Gauge,
        darkAccent: "dark:text-blue-400",
        darkBar: "dark:bg-blue-400",
        end: true,
      },
    ],
  },
  {
    label: "编排",
    items: [
      {
        to: "/channels",
        label: "通知通道",
        icon: Send,
        darkAccent: "dark:text-sky-400",
        darkBar: "dark:bg-sky-400",
      },
      {
        to: "/templates",
        label: "消息模板",
        icon: FileText,
        darkAccent: "dark:text-indigo-400",
        darkBar: "dark:bg-indigo-400",
      },
      {
        to: "/routes",
        label: "路由规则",
        icon: Route,
        darkAccent: "dark:text-violet-400",
        darkBar: "dark:bg-violet-400",
      },
      {
        to: "/tokens",
        label: "访问令牌",
        icon: ShieldCheck,
        darkAccent: "dark:text-amber-400",
        darkBar: "dark:bg-amber-400",
      },
    ],
  },
  {
    label: "运行记录",
    items: [
      {
        to: "/messages",
        label: "消息记录",
        icon: MessageSquareText,
        darkAccent: "dark:text-blue-400",
        darkBar: "dark:bg-blue-400",
      },
      {
        to: "/deliveries",
        label: "投递任务",
        icon: Activity,
        darkAccent: "dark:text-emerald-400",
        darkBar: "dark:bg-emerald-400",
      },
      {
        to: "/dead-letters",
        label: "死信任务",
        icon: ArchiveX,
        darkAccent: "dark:text-rose-400",
        darkBar: "dark:bg-rose-400",
      },
      {
        to: "/digests",
        label: "摘要桶",
        icon: Boxes,
        darkAccent: "dark:text-purple-400",
        darkBar: "dark:bg-purple-400",
      },
    ],
  },
  {
    label: "系统",
    items: [
      {
        to: "/settings",
        label: "系统设置",
        icon: Settings,
        darkAccent: "dark:text-slate-300",
        darkBar: "dark:bg-slate-300",
      },
      {
        to: "/audit",
        label: "审计日志",
        icon: FileClock,
        darkAccent: "dark:text-slate-300",
        darkBar: "dark:bg-slate-300",
      },
    ],
  },
];

const ALL_ITEMS = NAV_GROUPS.flatMap((g) => g.items);

function formatBuildMeta(buildInfo: BuildInfo | null) {
  const version = buildInfo?.version?.trim() || "";
  const rawCommit = buildInfo?.commit?.trim() || "";
  const shortCommit =
    rawCommit && rawCommit !== "unknown" ? rawCommit.slice(0, 7) : "";
  const rawBuildTime = buildInfo?.build_time?.trim() || "";
  let buildTime = "";
  if (rawBuildTime && rawBuildTime !== "unknown") {
    buildTime = Number.isFinite(Date.parse(rawBuildTime))
      ? formatDate(rawBuildTime)
      : rawBuildTime;
  }
  const badge =
    version === "dev" && shortCommit ? `dev · ${shortCommit}` : version;
  return { version, shortCommit, buildTime, badge };
}

function RouteFallback() {
  return (
    <div className="flex h-64 items-center justify-center text-xs text-muted-foreground">
      <Loader2 className="mr-2 size-4 animate-spin" />
      加载模块中...
    </div>
  );
}

export function AdminLayout() {
  const { user, buildInfo, logout } = useAuth();
  const { mode, label: themeLabel, cycleMode } = useTheme();
  const location = useLocation();
  const { barState, statusPhase } = useLoadingIndicator();

  const [collapsed, setCollapsed] = React.useState(false);
  const [mobileOpen, setMobileOpen] = React.useState(false);

  const buildMeta = React.useMemo(
    () => formatBuildMeta(buildInfo),
    [buildInfo],
  );

  const currentItem = React.useMemo(() => {
    const exact = ALL_ITEMS.find((item) => item.to === location.pathname);
    if (exact) return exact;
    return ALL_ITEMS.find(
      (item) => item.to !== "/" && location.pathname.startsWith(`${item.to}/`),
    );
  }, [location.pathname]);

  const currentSection = currentItem?.label ?? "控制台";

  React.useEffect(() => {
    document.title = `${currentSection} · NotifyRelay`;
  }, [currentSection]);

  React.useEffect(() => {
    setMobileOpen(false);
  }, [location.pathname]);

  React.useEffect(() => {
    if (!mobileOpen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") setMobileOpen(false);
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [mobileOpen]);

  const ThemeIcon = mode === "light" ? Sun : mode === "dark" ? Moon : Monitor;

  const renderNavContent = (isCollapsed: boolean) => (
    <div className="flex h-full flex-col">
      <div
        className={cn(
          "flex h-13 shrink-0 items-center border-b border-border px-3",
          isCollapsed ? "justify-center" : "justify-between",
        )}
      >
        <div
          className={cn(
            "flex items-center gap-2.5 overflow-hidden",
            isCollapsed && "hidden",
          )}
        >
          <span className="flex size-7 shrink-0 items-center justify-center rounded-md border border-border bg-card">
            <img src="/favicon.svg" alt="" className="size-4" />
          </span>
          <div className="min-w-0 leading-tight">
            <p className="truncate text-sm font-semibold tracking-tight text-foreground">
              NotifyRelay
            </p>
            <p className="font-mono text-[10px] font-medium tracking-wider text-muted-foreground">
              RELAY CONSOLE
            </p>
          </div>
        </div>
        <Button
          variant="ghost"
          size="icon-sm"
          className="hidden lg:inline-flex"
          title={isCollapsed ? "展开导航" : "收起导航"}
          aria-label={isCollapsed ? "展开导航" : "收起导航"}
          onClick={() => setCollapsed((prev) => !prev)}
        >
          {isCollapsed ? <PanelLeftOpen /> : <PanelLeftClose />}
        </Button>
        <Button
          variant="ghost"
          size="icon-sm"
          className="lg:hidden"
          title="关闭导航"
          aria-label="关闭导航"
          onClick={() => setMobileOpen(false)}
        >
          <X />
        </Button>
      </div>

      <nav
        aria-label="管理端导航"
        className="flex-1 space-y-5 overflow-y-auto px-2.5 py-4"
      >
        {NAV_GROUPS.map((group) => (
          <div key={group.label} className="space-y-0.5">
            {!isCollapsed && (
              <p className="px-2.5 pb-1 text-[11px] font-medium tracking-wider text-muted-foreground/85 uppercase">
                {group.label}
              </p>
            )}
            {group.items.map((item) => {
              const Icon = item.icon;
              const link = (
                <NavLink
                  key={item.to}
                  to={item.to}
                  end={item.end}
                  className={({ isActive }) =>
                    cn(
                      "group relative flex items-center gap-2.5 rounded-md px-2.5 py-1.5 text-[13px] font-medium transition-colors",
                      isCollapsed && "justify-center px-0",
                      isActive
                        ? "bg-indigo-50 text-indigo-700 dark:bg-card dark:text-foreground dark:shadow-xs dark:ring-1 dark:ring-border/90"
                        : "text-muted-foreground hover:bg-gray-100 hover:text-foreground dark:hover:bg-card/60",
                    )
                  }
                >
                  {({ isActive }) => (
                    <>
                      {isActive && !isCollapsed && (
                        <span
                          aria-hidden="true"
                          className={cn(
                            "absolute top-1.5 bottom-1.5 left-0 w-[3px] rounded-r-full bg-indigo-600",
                            item.darkBar,
                          )}
                        />
                      )}
                      <Icon
                        className={cn(
                          "size-4 shrink-0 stroke-[1.8] transition-colors",
                          isActive
                            ? cn("text-indigo-600", item.darkAccent)
                            : "text-slate-500 group-hover:text-foreground dark:text-muted-foreground/85",
                        )}
                      />
                      {!isCollapsed && (
                        <span className="truncate">{item.label}</span>
                      )}
                    </>
                  )}
                </NavLink>
              );

              if (isCollapsed) {
                return (
                  <Tooltip key={item.to}>
                    <TooltipTrigger asChild>{link}</TooltipTrigger>
                    <TooltipContent side="right">{item.label}</TooltipContent>
                  </Tooltip>
                );
              }
              return link;
            })}
          </div>
        ))}
      </nav>

      <footer
        className={cn(
          "border-t border-border py-3",
          isCollapsed ? "flex justify-center px-2" : "px-3.5",
        )}
      >
        {isCollapsed ? (
          <Tooltip>
            <TooltipTrigger asChild>
              <button
                type="button"
                aria-label={
                  buildMeta.badge
                    ? `本地实例，版本 ${buildMeta.badge}`
                    : "本地实例"
                }
                className="flex size-8 items-center justify-center rounded-md transition-colors hover:bg-gray-100 dark:hover:bg-card/60"
              >
                <span className="relative flex size-2 shrink-0">
                  <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-emerald-400 opacity-50" />
                  <span className="relative inline-flex size-2 rounded-full bg-emerald-600 dark:bg-emerald-500" />
                </span>
              </button>
            </TooltipTrigger>
            <TooltipContent side="right" className="space-y-0.5 py-1.5">
              <p className="font-medium">本地实例</p>
              {buildMeta.version && (
                <p className="font-mono text-[11px] opacity-90">
                  版本：{buildMeta.version}
                </p>
              )}
              {buildMeta.shortCommit && (
                <p className="font-mono text-[11px] opacity-90">
                  提交：{buildMeta.shortCommit}
                </p>
              )}
              {buildMeta.buildTime && (
                <p className="font-mono text-[11px] opacity-90">
                  构建：{buildMeta.buildTime}
                </p>
              )}
            </TooltipContent>
          </Tooltip>
        ) : buildMeta.badge ? (
          <Tooltip>
            <TooltipTrigger asChild>
              <div
                tabIndex={0}
                className="flex cursor-default items-center gap-2.5 rounded-md outline-none focus-visible:ring-2 focus-visible:ring-ring"
              >
                <span className="relative flex size-2 shrink-0">
                  <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-emerald-400 opacity-50" />
                  <span className="relative inline-flex size-2 rounded-full bg-emerald-600 dark:bg-emerald-500" />
                </span>
                <div className="min-w-0 flex-1 leading-tight">
                  <div className="flex items-center justify-between gap-2">
                    <p className="truncate text-xs font-medium text-foreground">
                      本地实例
                    </p>
                    <span
                      data-testid="sidebar-version"
                      className="max-w-[120px] shrink-0 truncate rounded bg-muted/80 px-1.5 py-0.5 font-mono text-[10px] font-medium text-muted-foreground ring-1 ring-border/70"
                    >
                      {buildMeta.badge}
                    </span>
                  </div>
                  <p className="mt-0.5 truncate text-[11px] text-muted-foreground">
                    管理会话可用
                  </p>
                </div>
              </div>
            </TooltipTrigger>
            <TooltipContent side="right" className="space-y-0.5 py-1.5">
              <p className="font-mono text-[11px]">版本：{buildMeta.version}</p>
              {buildMeta.shortCommit && (
                <p className="font-mono text-[11px] opacity-90">
                  提交：{buildMeta.shortCommit}
                </p>
              )}
              {buildMeta.buildTime && (
                <p className="font-mono text-[11px] opacity-90">
                  构建：{buildMeta.buildTime}
                </p>
              )}
            </TooltipContent>
          </Tooltip>
        ) : (
          <div className="flex items-center gap-2.5">
            <span className="relative flex size-2 shrink-0">
              <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-emerald-400 opacity-50" />
              <span className="relative inline-flex size-2 rounded-full bg-emerald-600 dark:bg-emerald-500" />
            </span>
            <div className="min-w-0 leading-tight">
              <p className="truncate text-xs font-medium text-foreground">
                本地实例
              </p>
              <p className="truncate text-[11px] text-muted-foreground">
                管理会话可用
              </p>
            </div>
          </div>
        )}
      </footer>
    </div>
  );

  return (
    <div className="flex min-h-screen bg-background text-foreground">
      <a
        href="#main-content"
        className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:rounded-md focus:bg-primary focus:px-3 focus:py-1.5 focus:text-xs focus:text-primary-foreground"
      >
        跳到主要内容
      </a>

      {/* Desktop Sidebar */}
      <aside
        aria-label="主导航"
        className={cn(
          "sticky top-0 hidden h-screen shrink-0 border-r border-border bg-sidebar transition-[width] duration-200 lg:block",
          collapsed ? "w-14" : "w-58",
        )}
      >
        {renderNavContent(collapsed)}
      </aside>

      {/* Mobile Drawer */}
      {mobileOpen && (
        <div className="fixed inset-0 z-50 lg:hidden">
          <div
            className="fixed inset-0 bg-zinc-950/40 backdrop-blur-[2px]"
            aria-hidden="true"
            onClick={() => setMobileOpen(false)}
          />
          <aside
            aria-label="主导航"
            aria-modal="true"
            className="fixed inset-y-0 left-0 z-10 w-64 border-r border-border bg-sidebar shadow-xl"
          >
            {renderNavContent(false)}
          </aside>
        </div>
      )}

      {/* Main Column */}
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="sticky top-0 z-30 flex h-13 shrink-0 items-center justify-between gap-3 border-b border-border bg-topbar/95 px-4 backdrop-blur-sm sm:px-6 lg:px-8">
          <div className="flex items-center gap-2.5">
            <Button
              variant="ghost"
              size="icon-sm"
              className="lg:hidden"
              title="打开导航"
              aria-label="打开导航"
              aria-expanded={mobileOpen}
              onClick={() => setMobileOpen(true)}
            >
              <Menu />
            </Button>
            <div className="flex items-center gap-2 text-sm">
              <span className="hidden text-muted-foreground sm:inline">
                工作区
              </span>
              <span className="hidden text-border sm:inline">/</span>
              <span className="inline-flex items-center gap-1.5 font-semibold text-foreground">
                {currentItem && (
                  <currentItem.icon
                    className={cn(
                      "size-3.5 text-slate-500",
                      currentItem.darkAccent,
                    )}
                    aria-hidden="true"
                  />
                )}
                {currentSection}
              </span>
              {statusPhase !== "idle" && (
                <span
                  role="status"
                  aria-live="polite"
                  className={cn(
                    "ml-1 inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11px] font-medium transition-colors",
                    statusPhase === "slow"
                      ? "border-amber-200 bg-amber-50 text-amber-700 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-300"
                      : "border-border bg-muted/70 text-muted-foreground",
                  )}
                >
                  <Loader2 className="size-3 animate-spin" aria-hidden="true" />
                  <span>
                    {statusPhase === "slow" ? "网络较慢，正在加载…" : "加载中…"}
                  </span>
                </span>
              )}
            </div>
          </div>

          <div className="flex items-center gap-1.5">
            <Button
              variant="ghost"
              size="icon-sm"
              title={themeLabel}
              aria-label={themeLabel}
              onClick={cycleMode}
            >
              <ThemeIcon />
            </Button>
            <div className="mx-1 h-4 w-px bg-border" />
            <div className="flex items-center gap-2 rounded-md border border-border bg-card py-1 pr-1 pl-2">
              <span
                aria-hidden="true"
                className="flex size-5 items-center justify-center rounded-full bg-indigo-50 font-mono text-[10px] font-semibold text-indigo-700 ring-1 ring-indigo-600/15 dark:bg-blue-400/15 dark:text-blue-300 dark:ring-blue-400/25"
              >
                {user?.username?.slice(0, 1).toUpperCase() ?? "A"}
              </span>
              <span className="hidden text-xs font-medium text-foreground sm:inline">
                {user?.username}
              </span>
              <Button
                variant="ghost"
                size="icon-sm"
                className="size-6 text-muted-foreground hover:text-red-600 dark:hover:text-rose-400"
                title="退出登录"
                aria-label="退出登录"
                onClick={() => void logout()}
              >
                <LogOut className="size-3.5" />
              </Button>
            </div>
          </div>
          {barState !== "idle" && (
            <div
              aria-hidden="true"
              data-loading-bar={barState}
              className="nr-topbar-bar"
            >
              <div
                className={
                  barState === "active"
                    ? "nr-topbar-bar-indicator"
                    : "nr-topbar-bar-finishing"
                }
              />
            </div>
          )}
        </header>

        <main
          id="main-content"
          tabIndex={-1}
          className="w-full flex-1 px-4 py-6 focus:outline-none sm:px-6 lg:px-8"
        >
          <div key={location.pathname} className="nr-page-enter">
            <RouteErrorBoundary resetKey={location.pathname}>
              <React.Suspense fallback={<RouteFallback />}>
                <Outlet />
              </React.Suspense>
            </RouteErrorBoundary>
          </div>
        </main>
      </div>
    </div>
  );
}
