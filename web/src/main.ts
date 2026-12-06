import { createApp } from "vue";
import { createPinia } from "pinia";
import { ElDialog } from "element-plus";
import "element-plus/es/components/dialog/style/css";
import "element-plus/es/components/message-box/style/css";
import "./styles/tokens.css";
import "./styles/base.css";
import "./styles/layout.css";
import "./styles/components.css";
import "./styles/pages.css";
import App from "./App.vue";
import { router } from "./router";
import { initTheme } from "./composables/useTheme";

initTheme();
createApp(App).use(createPinia()).use(router).use(ElDialog).mount("#app");
