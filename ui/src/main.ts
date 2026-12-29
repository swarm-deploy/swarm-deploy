import { createApp } from "vue";
import { SwarmUI } from "@swarm-deploy/uikit/plugin";
import "@swarm-deploy/uikit/style.css";
import { createPinia } from "pinia";

import App from "./App.vue";
import { i18n } from "./i18n";
import { router } from "./router";
import { useConfigStore } from "./stores/config";
import "./style.css";

const app = createApp(App);
const pinia = createPinia();
app.use(pinia);
app.use(SwarmUI);
void useConfigStore(pinia).load();
app.use(router);
app.use(i18n);
app.mount("#app");
