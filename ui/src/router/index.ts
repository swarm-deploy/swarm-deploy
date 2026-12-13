import { createRouter, createWebHistory } from "vue-router";

import { getWebBasePath } from "../runtimeConfig";

import DeploymentsView from "../views/DeploymentsView.vue";
import ClusterView from "../views/ClusterView.vue";
import EventsView from "../views/EventsAlertsView.vue";
import GraphView from "../views/GraphView.vue";
import NetworkView from "../views/NetworkView.vue";
import NodeView from "../views/NodeView.vue";
import NetworksView from "../views/NetworksView.vue";
import OverviewView from "../views/OverviewView.vue";
import RecommendationsView from "../views/RecommendationsView.vue";
import RealtimeView from "../views/RealtimeView.vue";
import SecretDetailsView from "../views/SecretDetailsView.vue";
import SecretsView from "../views/SecretsView.vue";
import StackView from "../views/StackView.vue";
import ServiceView from "../views/ServiceView.vue";
import ServiceConfigView from "../views/ServiceConfigView.vue";

const CronView = () => import("../views/CronView.vue");

export const router = createRouter({
  history: createWebHistory(getWebBasePath()),
  routes: [
    { path: "/cron", name: "cron", component: CronView },
    { path: "/cron/runs", name: "cron-runs", component: CronView },
    { path: "/cron/jobs", name: "cron-jobs", component: CronView },
    { path: "/cron/runs/:runID", name: "cron-run-details", component: CronView },
    { path: "/stacks/:stack", name: "stack-details", component: StackView },
    { path: "/deployments", name: "deployments", component: DeploymentsView },
    {
      path: "/",
      redirect: "/overview",
    },
    {
      path: "/overview",
      name: "overview",
      component: OverviewView,
    },
    {
      path: "/realtime",
      name: "realtime",
      component: RealtimeView,
    },
    {
      path: "/graph",
      name: "graph",
      component: GraphView,
    },
    {
      path: "/alerts",
      name: "alerts",
      redirect: "/events?tab=alerts",
    },
    {
      path: "/events",
      name: "events",
      component: EventsView,
    },
    {
      path: "/recommendations",
      name: "recommendations",
      component: RecommendationsView,
    },
    {
      path: "/services/:stack/:service",
      name: "service-details",
      component: ServiceView,
    },
    {
      path: "/services/:stack/:service/configs/:config",
      name: "service-config",
      component: ServiceConfigView,
    },
    {
      path: "/cluster",
      name: "cluster",
      component: ClusterView,
    },
    {
      path: "/cluster/nodes/:id",
      name: "node-details",
      component: NodeView,
    },
    {
      path: "/networks",
      name: "networks",
      component: NetworksView,
    },
    {
      path: "/networks/:network",
      name: "network-details",
      component: NetworkView,
    },
    {
      path: "/secrets",
      name: "secrets",
      component: SecretsView,
      props: (route) => ({ initialSearch: typeof route.query.search === "string" ? route.query.search : "" }),
    },
    {
      path: "/secrets/:secret",
      name: "secret-details",
      component: SecretDetailsView,
    },
  ],
});
