import { createApp } from "vue";
import { createPinia } from "pinia";
import { ElDialog } from "element-plus";
import "element-plus/es/components/dialog/style/css";
import "element-plus/es/components/message-box/style/css";
import "./style.css";
import "./styles/tokens.css";
import "./styles/console.css";
import App from "./App.vue";
import { router } from "./router";

createApp(App).use(createPinia()).use(router).use(ElDialog).mount("#app");
