import { createRouter, createWebHistory } from "vue-router";
import DashboardPage from "../pages/dashboard/DashboardPage.vue";
import NewChannelPage from "../pages/channels/NewChannelPage.vue";
import TemplatesPage from "../pages/templates/TemplatesPage.vue";
import RoutesPage from "../pages/routes/RoutesPage.vue";
import TokensPage from "../pages/tokens/TokensPage.vue";
import MessagesPage from "../pages/messages/MessagesPage.vue";
import DeliveriesPage from "../pages/deliveries/DeliveriesPage.vue";
import DigestsPage from "../pages/digests/DigestsPage.vue";
import SettingsPage from "../pages/settings/SettingsPage.vue";
import AuditPage from "../pages/audit/AuditPage.vue";
import NotFoundPage from "../pages/NotFoundPage.vue";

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
