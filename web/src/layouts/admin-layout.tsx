import * as React from "react";
import { flushSync } from "react-dom";
import { useUpdates } from "@/hooks/use-updates";
import { UpdateDialog } from "@/components/shared/update-dialog";
import * as Drawer from "@radix-ui/react-dialog";
import { DirtyContext, useNavigationGuard } from "@/hooks/use-unsaved-changes";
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
  Smartphone,
  Server,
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
        to: "/agents",
        label: "节点管理",
        icon: Server,
        darkAccent: "dark:text-emerald-400",
        darkBar: "dark:bg-emerald-400",
      },
      {
        to: "/channels",
        label: "通知通道",
        icon: Send,
        darkAccent: "dark:text-sky-400",
        darkBar: "dark:bg-sky-400",
      },
      {
        to: "/devices",
        label: "客户端",
        icon: Smartphone,
        darkAccent: "dark:text-teal-400",
        darkBar: "dark:bg-teal-400",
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

function SidebarNav({
  collapsed,
  currentItem,
}: {
  collapsed: boolean;
  currentItem?: NavItem;
}) {
  const { pathname } = useLocation();
  const listRef = React.useRef<HTMLDivElement>(null);
  const indicatorRef = React.useRef<HTMLDivElement>(null);
  // 展开时触发器仍在 DOM 中，不能让悬停过的菜单各自记录打开状态。
  const [tooltipItem, setTooltipItem] = React.useState<string | null>(null);

  React.useEffect(() => {
    if (!collapsed) setTooltipItem(null);
  }, [collapsed]);

  React.useLayoutEffect(() => {
    const list = listRef.current!;
    const indicator = indicatorRef.current!;
    const active = list.querySelector<HTMLElement>('[aria-current="page"]');
    if (!active) {
      indicator.hidden = true;
      return;
    }

    // 指示器与链接共用滚动容器，按相对位置计算可保留小数像素，滚动时无需重新定位。
    const align = () => {
      const rect = active.getBoundingClientRect();
      indicator.hidden = !rect.height;
      if (indicator.hidden) return;
      indicator.style.height = `${rect.height}px`;
      indicator.style.transform = `translateY(${rect.top - list.getBoundingClientRect().top}px)`;
    };
    align();
    const observer = new ResizeObserver(align);
    observer.observe(list);
    observer.observe(active);
    return () => observer.disconnect();
  }, [pathname]);

  return (
    <nav
      aria-label="管理端导航"
      className="flex-1 overflow-x-hidden overflow-y-auto px-2.5 py-4"
    >
      <div ref={listRef} className="relative flex flex-col gap-5">
        <div
          ref={indicatorRef}
          aria-hidden="true"
          className="nr-nav-indicator pointer-events-none absolute inset-x-0 top-0 rounded-md bg-indigo-50 dark:bg-card dark:shadow-xs dark:ring-1 dark:ring-border/90"
        >
          <span
            className={cn(
              "nr-sidebar-label absolute top-1.5 bottom-1.5 left-0 w-[3px] rounded-r-full bg-indigo-600",
              currentItem?.darkBar,
            )}
          />
        </div>
        {NAV_GROUPS.map((group) => (
          <div key={group.label} className="relative space-y-0.5">
            <div className="relative overflow-hidden">
              <p className="nr-sidebar-label px-2.5 pb-1 text-caption font-medium text-muted-foreground">
                {group.label}
              </p>
              <span
                aria-hidden="true"
                className="nr-divider absolute inset-0 m-auto h-px w-4 bg-border"
              />
            </div>
            {group.items.map((item) => {
              const Icon = item.icon;
              // TooltipTrigger 会合并子元素的 className，需传入字符串，避免选中项也应用悬停背景。
              const isActive = currentItem === item;
              return (
                <Tooltip
                  key={item.to}
                  disableHoverableContent
                  open={collapsed && tooltipItem === item.to}
                  onOpenChange={(open) => {
                    if (!collapsed) return;
                    if (open) setTooltipItem(item.to);
                    else
                      setTooltipItem((prev) =>
                        prev === item.to ? null : prev,
                      );
                  }}
                >
                  <TooltipTrigger asChild>
                    <NavLink
                      to={item.to}
                      end={item.end}
                      className={cn(
                        "group grid grid-cols-[min(2.25rem,100%)_1fr] items-center overflow-hidden rounded-md py-1.5 text-label font-medium transition-colors",
                        isActive
                          ? "text-indigo-700 dark:text-foreground"
                          : "text-muted-foreground hover:bg-gray-100 hover:text-foreground dark:hover:bg-card/60",
                      )}
                    >
                      <Icon
                        className={cn(
                          "size-4 justify-self-center stroke-[1.8] transition-colors",
                          isActive
                            ? cn("text-indigo-600", item.darkAccent)
                            : "text-slate-500 group-hover:text-foreground dark:text-muted-foreground/85",
                        )}
                      />
                      <span className="nr-sidebar-label">{item.label}</span>
                    </NavLink>
                  </TooltipTrigger>
                  {collapsed && (
                    <TooltipContent side="right">{item.label}</TooltipContent>
                  )}
                </Tooltip>
              );
            })}
          </div>
        ))}
      </div>
    </nav>
  );
}

export function AdminLayout() {
  const { setDirty, canLogout } = useNavigationGuard();
  const reloadAfterUpdate = React.useCallback(() => {
    // 直到确认可以重载才解除离开提醒。重启失败或回退时仍需保护未保存的编辑。
    flushSync(() => setDirty(false));
    window.location.reload();
  }, [setDirty]);
  const [showUpdate, setShowUpdate] = React.useState(false);
  const { status: update, refresh: refreshUpdate } = useUpdates();
  const attention = update?.available || update?.stage === "ready";
  const ready = update?.stage === "ready";
  const menuRef = React.useRef<HTMLButtonElement>(null);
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

  const currentSection =
    currentItem?.label ??
    (location.pathname === "/account" ? "账号安全" : "控制台");

  React.useEffect(() => {
    document.title = `${currentSection} · NotifyRelay`;
  }, [currentSection]);

  React.useEffect(() => {
    setMobileOpen(false);
  }, [location.pathname]);

  React.useEffect(() => {
    if (!mobileOpen) return;
    const desktop = window.matchMedia("(min-width: 64rem)");
    const close = () => {
      if (desktop.matches) setMobileOpen(false);
    };
    desktop.addEventListener("change", close);
    return () => desktop.removeEventListener("change", close);
  }, [mobileOpen]);

  const ThemeIcon = mode === "light" ? Sun : mode === "dark" ? Moon : Monitor;

  const renderNavContent = (isCollapsed: boolean) => (
    <div className="flex h-full flex-col">
      <div className="flex h-13 shrink-0 items-center border-b border-border nr-sidebar-header px-3">
        <div className="nr-sidebar-label flex min-w-0 flex-1 items-center gap-2.5 overflow-hidden">
          <span className="flex size-7 shrink-0 items-center justify-center rounded-md border border-border bg-card">
            <img src="/favicon.svg" alt="" className="size-4" />
          </span>
          <div className="min-w-0 leading-tight">
            <p className="truncate text-sm font-semibold tracking-tight text-foreground">
              NotifyRelay
            </p>
            <p className="font-mono text-[0.625rem] font-medium tracking-wider text-muted-foreground">
              RELAY CONSOLE
            </p>
          </div>
        </div>
        <Button
          variant="ghost"
          size="icon-sm"
          className="hidden shrink-0 lg:inline-flex"
          aria-expanded={!isCollapsed}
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

      <SidebarNav collapsed={isCollapsed} currentItem={currentItem} />

      <footer className="shrink-0 border-t border-border px-2 py-3">
        <Tooltip>
          <TooltipTrigger asChild>
            <button
              type="button"
              onClick={() => {
                setMobileOpen(false);
                setShowUpdate(true);
              }}
              title={attention ? "有可用更新" : "查看系统更新"}
              aria-haspopup="dialog"
              aria-label={
                buildMeta.badge
                  ? `本地实例，版本 ${buildMeta.badge}` +
                    (attention ? "，有可用更新" : "")
                  : "本地实例"
              }
              className={cn(
                "nr-instance flex w-full cursor-pointer items-center overflow-x-clip rounded-md pr-1.5 text-left outline-none focus-visible:ring-2 focus-visible:ring-ring",
                isCollapsed && "hover:bg-gray-100 dark:hover:bg-card/60",
              )}
            >
              <span className="relative flex size-2 shrink-0">
                {isCollapsed && attention && (
                  <span className="absolute -top-2 -right-2 size-2 rounded-full bg-red-500" />
                )}
                <span className="absolute inline-flex size-full animate-ping rounded-full bg-emerald-400 opacity-50 motion-reduce:animate-none" />
                <span className="relative size-2 rounded-full bg-emerald-600 dark:bg-emerald-500" />
              </span>
              <span className="nr-sidebar-label ml-2.5 min-w-0 flex-1 leading-tight">
                <span className="flex items-center justify-between gap-2">
                  <span className="text-xs font-medium text-foreground">
                    本地实例
                  </span>
                  {buildMeta.badge && (
                    <span
                      data-testid="sidebar-version"
                      className="relative max-w-30 shrink-0 rounded bg-muted/80 px-1.5 py-0.5 font-mono text-xs font-medium text-muted-foreground ring-1 ring-border/70"
                    >
                      <span className="block truncate">{buildMeta.badge}</span>
                      {attention && (
                        <span
                          className="absolute right-0 -top-0.5 size-2 rounded-full bg-red-500 ring-2 ring-sidebar"
                          aria-hidden="true"
                        />
                      )}
                    </span>
                  )}
                </span>
                <span className="mt-0.5 block text-caption text-muted-foreground">
                  {ready
                    ? "校验完成，等待重启"
                    : update?.stage === "downloading"
                      ? "正在下载更新"
                      : update?.available
                        ? "发现新版本 " + update.latest_version
                        : update?.stage === "rolled_back"
                          ? "更新已回退"
                          : "管理会话可用"}
                </span>
              </span>
            </button>
          </TooltipTrigger>
          {(isCollapsed || buildMeta.badge) && (
            <TooltipContent side="right" className="space-y-0.5 py-1.5">
              {isCollapsed && <p className="font-medium">本地实例</p>}
              {buildMeta.version && (
                <p className="font-mono text-caption">
                  版本：{buildMeta.version}
                </p>
              )}
              {buildMeta.shortCommit && (
                <p className="font-mono text-caption">
                  提交：{buildMeta.shortCommit}
                </p>
              )}
              {buildMeta.buildTime && (
                <p className="font-mono text-caption">
                  构建：{buildMeta.buildTime}
                </p>
              )}
            </TooltipContent>
          )}
        </Tooltip>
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

      {showUpdate && (
        <UpdateDialog
          beforeRestart={canLogout}
          reload={reloadAfterUpdate}
          close={() => {
            setShowUpdate(false);
            void refreshUpdate();
          }}
        />
      )}
      {/* Desktop Sidebar */}
      <aside
        aria-label="主导航"
        data-collapsed={collapsed}
        className={cn(
          "nr-sidebar sticky top-0 hidden h-screen shrink-0 border-r border-border bg-sidebar lg:block",
          collapsed ? "w-14" : "w-58",
        )}
      >
        {renderNavContent(collapsed)}
      </aside>

      {/* Mobile Drawer */}
      <Drawer.Root open={mobileOpen} onOpenChange={setMobileOpen}>
        <Drawer.Portal>
          <Drawer.Overlay className="fixed inset-0 z-50 bg-zinc-950/40 backdrop-blur-[2px]" />
          <Drawer.Content
            aria-describedby={undefined}
            onCloseAutoFocus={(event) => {
              event.preventDefault();
              menuRef.current?.focus();
            }}
            onClick={(event) => {
              if ((event.target as Element).closest("a")) setMobileOpen(false);
            }}
            className="fixed inset-y-0 left-0 z-50 w-64 max-w-full border-r border-border bg-sidebar shadow-xl"
          >
            <Drawer.Title className="sr-only">主导航</Drawer.Title>
            {renderNavContent(false)}
          </Drawer.Content>
        </Drawer.Portal>
      </Drawer.Root>

      {/* Main Column */}
      <div
        className="@container/shell flex min-w-0 flex-1 flex-col"
        style={
          {
            "--sidebar-width": collapsed ? "3.5rem" : "14.5rem",
          } as React.CSSProperties
        }
      >
        <header className="sticky top-0 z-30 flex h-13 shrink-0 items-center justify-between gap-3 border-b border-border bg-topbar/95 px-4 backdrop-blur-sm sm:px-6 lg:px-8 @max-[18rem]/shell:gap-1 @max-[18rem]/shell:px-2">
          <div className="flex items-center gap-2.5">
            <Button
              variant="ghost"
              size="icon-sm"
              className="lg:hidden"
              ref={menuRef}
              title="打开导航"
              aria-label="打开导航"
              aria-expanded={mobileOpen}
              onClick={() => setMobileOpen(true)}
            >
              <Menu />
            </Button>
            <div className="flex items-center gap-2 text-sm @max-[18rem]/shell:sr-only">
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
                    "ml-1 inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 text-caption font-medium transition-colors",
                    statusPhase === "slow"
                      ? "border-amber-200 bg-amber-50 text-amber-700 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-300"
                      : "border-border bg-muted/70 text-muted-foreground",
                  )}
                >
                  <Loader2 className="size-3 animate-spin" aria-hidden="true" />
                  <span className="hidden sm:inline">
                    {statusPhase === "slow" ? "网络较慢，正在加载…" : "加载中…"}
                  </span>
                </span>
              )}
            </div>
          </div>

          <div className="flex items-center gap-1.5 @max-[18rem]/shell:gap-1">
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
              <NavLink
                to="/account"
                aria-label="账号安全"
                title="账号安全"
                className="flex min-h-6 items-center gap-2 hover:underline"
              >
                <span
                  aria-hidden="true"
                  className="flex size-5 items-center justify-center rounded-full bg-indigo-50 font-mono text-xs font-semibold text-indigo-700 ring-1 ring-indigo-600/15 dark:bg-blue-400/15 dark:text-blue-300 dark:ring-blue-400/25"
                >
                  {user?.username?.slice(0, 1).toUpperCase() ?? "A"}
                </span>
                <span className="hidden max-w-40 truncate text-xs font-medium text-foreground sm:inline">
                  {user?.username}
                </span>
              </NavLink>
              <Button
                variant="ghost"
                size="icon-sm"
                className="size-6 text-muted-foreground hover:text-red-600 dark:hover:text-rose-400"
                title="退出登录"
                aria-label="退出登录"
                onClick={async () => {
                  if (await canLogout()) await logout();
                }}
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
          className="w-full flex-1 px-4 py-6 focus:outline-none sm:px-6 lg:px-8 @max-[18rem]/shell:px-2"
        >
          <div key={location.pathname} className="nr-page-enter">
            <RouteErrorBoundary resetKey={location.pathname}>
              <React.Suspense fallback={<RouteFallback />}>
                <DirtyContext.Provider value={setDirty}>
                  <Outlet />
                </DirtyContext.Provider>
              </React.Suspense>
            </RouteErrorBoundary>
          </div>
        </main>
      </div>
    </div>
  );
}
