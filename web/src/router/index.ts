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
