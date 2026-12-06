import { ref } from "vue";
import { createRouter, createWebHistory } from "vue-router";

const DashboardPage = () => import("../pages/dashboard/DashboardPage.vue");
const NewChannelPage = () => import("../pages/channels/NewChannelPage.vue");
const TemplatesPage = () => import("../pages/templates/TemplatesPage.vue");
const RoutesPage = () => import("../pages/routes/RoutesPage.vue");
const TokensPage = () => import("../pages/tokens/TokensPage.vue");
const MessagesPage = () => import("../pages/messages/MessagesPage.vue");
const DeliveriesPage = () => import("../pages/deliveries/DeliveriesPage.vue");
const DigestsPage = () => import("../pages/digests/DigestsPage.vue");
const SettingsPage = () => import("../pages/settings/SettingsPage.vue");
const AuditPage = () => import("../pages/audit/AuditPage.vue");
const NotFoundPage = () => import("../pages/NotFoundPage.vue");

const routePreloaders: Record<string, () => Promise<unknown>> = {
  "/": DashboardPage,
  "/channels": NewChannelPage,
  "/templates": TemplatesPage,
  "/routes": RoutesPage,
  "/tokens": TokensPage,
  "/messages": MessagesPage,
  "/deliveries": DeliveriesPage,
  "/dead-letters": DeliveriesPage,
  "/digests": DigestsPage,
  "/settings": SettingsPage,
  "/audit": AuditPage,
};

const prefetchedRoutes = new Set<string>();

export function prefetchRoute(path: string) {
  if (prefetchedRoutes.has(path)) return;
  const loader = routePreloaders[path];
  if (!loader) return;
  prefetchedRoutes.add(path);
  void loader().catch(() => {
    prefetchedRoutes.delete(path);
  });
}

export const isRouteLoading = ref(false);
let routeLoadingTimer = 0;

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: "/", component: DashboardPage },
    { path: "/channels", component: NewChannelPage },
    { path: "/templates", component: TemplatesPage },
    { path: "/routes", component: RoutesPage },
    { path: "/tokens", component: TokensPage },
    { path: "/messages", component: MessagesPage },
    {
      path: "/deliveries",
      component: DeliveriesPage,
      props: { initialMode: "all" },
    },
    {
      path: "/dead-letters",
      component: DeliveriesPage,
      props: { initialMode: "dead" },
    },
    { path: "/digests", component: DigestsPage },
    { path: "/settings", component: SettingsPage },
    { path: "/audit", component: AuditPage },
    { path: "/:pathMatch(.*)*", component: NotFoundPage },
  ],
});

router.beforeEach((to, from) => {
  if (to.path === from.path) return;
  globalThis.clearTimeout(routeLoadingTimer);
  routeLoadingTimer = globalThis.setTimeout(() => {
    isRouteLoading.value = true;
  }, 80);
});

const finishRouteLoading = () => {
  globalThis.clearTimeout(routeLoadingTimer);
  routeLoadingTimer = 0;
  isRouteLoading.value = false;
};

router.afterEach(finishRouteLoading);
router.onError(finishRouteLoading);
