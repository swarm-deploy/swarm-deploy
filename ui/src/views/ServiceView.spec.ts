import { createPinia } from "pinia";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";

import AppStatusBadge from "../components/common/AppStatusBadge.vue";
import DeploymentDetailsModal from "../components/overview/DeploymentDetailsModal.vue";
import SecretDetailsView from "./SecretDetailsView.vue";
import ServiceConfigView from "./ServiceConfigView.vue";
import { useConfigStore } from "../stores/config";
import ServiceView from "./ServiceView.vue";

vi.hoisted(() => {
  window.matchMedia = () => ({ matches: false }) as MediaQueryList;
});

const api = vi.hoisted(() => ({
  fetchDeployment: vi.fn(),
  fetchNetworks: vi.fn(),
  fetchSecretByName: vi.fn(),
  fetchServiceDeployments: vi.fn(),
  fetchServiceStatus: vi.fn(),
  fetchServices: vi.fn(),
  fetchSwarmServices: vi.fn(),
  getServiceSyncPause: vi.fn(),
  setServiceSyncPause: vi.fn(),
}));

vi.mock("../api/cluster", () => ({ fetchNetworks: api.fetchNetworks, fetchClusterInfo: vi.fn().mockResolvedValue({ journal_enabled: false }) }));
vi.mock("../api/overview", async (importOriginal) => ({
  ...await importOriginal<typeof import("../api/overview")>(),
  fetchDeployment: api.fetchDeployment,
  fetchServiceDeployments: api.fetchServiceDeployments,
  fetchServiceStatus: api.fetchServiceStatus,
}));
vi.mock("../api/secrets", () => ({ fetchSecretByName: api.fetchSecretByName }));
vi.mock("../api/services", () => ({
  fetchServices: api.fetchServices,
  fetchSwarmServices: api.fetchSwarmServices,
}));
vi.mock("../api/syncPauses", async (importOriginal) => ({
  ...await importOriginal<typeof import("../api/syncPauses")>(),
  getServiceSyncPause: api.getServiceSyncPause,
  setServiceSyncPause: api.setServiceSyncPause,
}));

const date = "2026-10-04T18:00:00Z";
const image = "registry.example.test/infra/api:v2.3.1";
const imageDigest = "sha256:" + "1234567890abcdef".repeat(4);
const liveAPI = {
  id: "service-id", name: "api", full_name: "infra_api", stack: "infra", mode: "replicated",
  replicas: { running: 2, desired: 2 },
  created_at: date, endpoint_mode: "vip",
  published_ports: [{ published_port: 8080, target_port: 80, protocol: "tcp" }],
  update_parallelism: 1,
  network_targets: ["overlay-id"],
};
const liveWorker = {
  ...liveAPI, id: "worker-id", name: "worker", full_name: "infra_worker",
  replicas: { running: 1, desired: 1 },
};
const storedSpec = {
  image,
  mode: "replicated",
  replicas: 2,
  labels: {
    docker: { "com.docker.stack.namespace": "infra" },
    custom: { "swarm-deploy.gitops": "true", environment: "production", team: "platform" },
  },
  network: [{ target: "overlay-id" }],
  secrets: [{ secret_name: "api-token" }],
  configs: [{ config_id: "config-id", config_name: "api-config", target: "/etc/api.yaml" }],
};
const blank = { template: "<div />" };

async function mountPage(path = "/services/infra/api", pinia = createPinia()) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: "/services/:stack/:service", name: "service-details", component: ServiceView },
      { path: "/services/:stack/:service/configs/:config", name: "service-config", component: ServiceConfigView },
      { path: "/secrets", name: "secrets", component: blank },
      { path: "/secrets/:secret", name: "secret-details", component: SecretDetailsView },
      { path: "/networks/:network", name: "network-details", component: blank },
      { path: "/stacks/:stack", name: "stack-details", component: blank },
      { path: "/realtime", name: "realtime", component: blank },
      { path: "/deployments", name: "deployments", component: blank },
    ],
  });
  await router.push(path);
  const wrapper = mount({
    components: { DeploymentDetailsModal },
    template: "<RouterView /><DeploymentDetailsModal />",
  }, { attachTo: document.body, global: { plugins: [pinia, router] } });
  cleanup.push(() => wrapper.unmount());
  await flushPromises();
  return wrapper;
}

const cleanup: Array<() => void> = [];
beforeEach(() => {
  vi.clearAllMocks();
  api.fetchServices.mockResolvedValue({
    services: [{
      name: "api", stack: "infra", image, type_title: "Application",
      description: "Serves the API", repository_url: "https://github.com/example/api",
      web_routes: [
        { domain: "api.example.test", address: "10.0.0.12", port: "443" },
        { domain: "app.example.test", address: "app.example.test/api", port: "" },
      ],
    }],
  });
  api.fetchServiceStatus.mockResolvedValue({
    stack: "infra",
    service: "api",
    links: [{ type: "Dashboard", url: "https://monitoring.example.test/api" }],
    spec: storedSpec,
  });
  api.fetchSwarmServices.mockResolvedValue({ services: [liveAPI, liveWorker, { ...liveWorker, id: "unrelated", full_name: "infra_other", network_targets: ["unrelated"] }] });
  api.fetchNetworks.mockResolvedValue({
    networks: [{
      id: "overlay-id", name: "infra-overlay", scope: "swarm", driver: "overlay", attachable: true,
      internal: false, ingress: false, ipam: [{ subnet: "10.0.4.0/24", gateway: "10.0.4.1" }],
    }],
  });
  api.fetchServiceDeployments.mockResolvedValue({
    deployments: [
      { id: "latest", image, image_version: "v2.3.1", image_digest: imageDigest, application_revision: "abc123456789", status: "succeeded", created_at: date },
      { id: "older", image_version: "v2.3.0", status: "superseded", created_at: date },
    ],
  });
  api.fetchDeployment.mockResolvedValue({
    id: "latest", stack: "infra", status: "succeeded", started_at: date,
    resources: { services: 1, configs: 1, secrets: 1, networks: 1, volumes: 0 },
    summary: { added: 0, changed: 1, removed: 0, redacted: 0 },
  });
  api.fetchSecretByName.mockResolvedValue({ id: "secret-id", name: "api-token", labels: {}, used_by: [] });
});
afterEach(() => {
  cleanup.splice(0).forEach((dispose) => dispose());
  vi.unstubAllGlobals();
});

describe("ServiceView", () => {
  it("opens the selected live service's Cron history in Realtime", async () => {
    api.fetchSwarmServices.mockResolvedValue({ services: [{ ...liveAPI, cron: true }, liveWorker] });
    const pinia = createPinia();
    const wrapper = await mountPage(undefined, pinia);
    expect(wrapper.find('a[href*="cronHistory"]').exists()).toBe(false);
    useConfigStore(pinia).cronEnabled = true;
    await flushPromises();
    expect(wrapper.get('a[href*="cronHistory"]').attributes("href")).toBe("/realtime?stack=infra&service=api&cronHistory=1");
    expect(wrapper.get('a[href*="cronHistory"]').text()).toBe("Run history");
  });

  it("omits Cron history for an ordinary service", async () => {
    const pinia = createPinia();
    useConfigStore(pinia).cronEnabled = true;
    const wrapper = await mountPage(undefined, pinia);
    expect(wrapper.find('a[href*="cronHistory"]').exists()).toBe(false);
  });

  it("closes the service actions when clicking outside", async () => {
    const wrapper = await mountPage();
    const menu = wrapper.get<HTMLDetailsElement>(".app-action-menu");
    menu.element.open = true;
    await menu.get(".app-action-menu-items").trigger("click");
    expect(menu.element.open).toBe(true);
    document.body.click();
    expect(menu.element.open).toBe(false);
  });

  it("shows service metadata and the live status with a scoped Realtime link", async () => {
    const wrapper = await mountPage();
    const header = wrapper.get(".service-heading");
    expect(header.get('[aria-label="Service actions"]').text()).toBe("⋯");
    expect(header.get(".app-action-menu-items").text()).toBe("Pause sync");
    expect(header.find(".app-action-menu-items a").exists()).toBe(false);
    expect(header.findAll(".app-status-badge").map((badge) => badge.text())).toEqual(["2 / 2 replicas"]);
    expect(header.get('a[href="/stacks/infra"]').text()).toBe("infra");
    expect(header.text()).not.toContain("Dashboard");
    expect(header.text()).not.toMatch(/Last deployment|Succeeded/i);
    expect(header.text()).not.toContain("Application");
    expect(header.get('a[aria-label="Open api in Realtime"]').attributes("href")).toBe("/realtime?stack=infra&service=api");
    expect(wrapper.get("#service-metadata-title").text()).toBe("Service");
    const table = wrapper.get('table[aria-label="Service"]');
    const repository = table.get('a[href="https://github.com/example/api"]');
    expect(repository.text()).toBe("example/api");
    expect(repository.attributes("target")).toBe("_blank");
    expect(repository.find("svg").exists()).toBe(true);
    expect(table.findAll("th").map((th) => th.text())).toEqual([
      "Type", "Description", "Mode", "Published port",
      "Update strategy", "Image", "Repository", "Links", "Web Routes", "Created", "Labels",
    ]);
    for (const value of ["Application", "Serves the API", "replicated", "8080 → 80/tcp", "Rolling / parallelism 1", image, "api.example.test (10.0.0.12:443)"]) {
      expect(table.text()).toContain(value);
    }
    expect(table.findAll("li").map((item) => item.text())).toContain("app.example.test/api");
    const link = table.get('a[href="https://monitoring.example.test/api"]');
    expect(link.text()).toBe("Dashboard");
    expect(link.attributes("target")).toBe("_blank");
    expect(table.get("time").attributes("datetime")).toBe(date);
    expect(wrapper.get('table[aria-label="Service resources"]').findAll("tbody th").map((th) => th.text())).toEqual([
      "Reservation", "Limit",
    ]);
  });

  it.each([undefined, "", " ", "github.com/org/repo", "org/repo", "/org/repo"])("hides the Repository row for %j", async (repositoryURL) => {
    api.fetchServices.mockResolvedValueOnce({ services: [{ name: "api", stack: "infra", repository_url: repositoryURL }] });
    const wrapper = await mountPage();
    const table = wrapper.get('table[aria-label="Service"]');

    expect(table.findAll("th").map((heading) => heading.text())).not.toContain("Repository");
  });

  it.each([
    "javascript:alert(1)",
    "JaVaScRiPt:alert(1)",
    "java\tscript:alert(1)",
    "data:text/html,<script>alert(1)</script>",
  ])("does not offer active service metadata links for %j", async (unsafeURL) => {
    api.fetchServices.mockResolvedValueOnce({ services: [{ name: "api", stack: "infra", repository_url: unsafeURL }] });
    api.fetchServiceStatus.mockResolvedValueOnce({
      stack: "infra", service: "api", spec: storedSpec,
      links: [
        { type: "Unsafe dashboard", url: unsafeURL },
        { type: "OpenAPI", url: "https://api.example.test/openapi.json" },
      ],
    });
    const wrapper = await mountPage();
    const table = wrapper.get('table[aria-label="Service"]');

    expect(table.findAll("a").some((link) => link.attributes("href") === unsafeURL)).toBe(false);
    expect(table.get('a[href="https://api.example.test/openapi.json"]').text()).toBe("OpenAPI");
  });

  it("keeps relative dashboard links and protocol-relative repository URLs navigable", async () => {
    api.fetchServices.mockResolvedValueOnce({ services: [{ name: "api", stack: "infra", repository_url: "//git.example.test/org/repo" }] });
    api.fetchServiceStatus.mockResolvedValueOnce({
      stack: "infra", service: "api", spec: storedSpec,
      links: [{ type: "Grafana", url: "/grafana/d/api" }],
    });
    const wrapper = await mountPage();
    const table = wrapper.get('table[aria-label="Service"]');

    expect(table.get(`a[href="${window.location.protocol}//git.example.test/org/repo"]`).text()).toBe("org/repo");
    expect(table.get(`a[href="${window.location.origin}/grafana/d/api"]`).text()).toBe("Grafana");
  });

  it.each([
    { href: "https://gitlab.com/org/team/repo.git?ref=main#readme", label: "org/team/repo.git", icon: true },
    { href: "https://bitbucket.org/org/repo", label: "org/repo", icon: true },
    { href: "https://git.example.test:8443/org/repo", label: "org/repo", icon: false },
  ])("displays the repository path for $href", async ({ href, label, icon }) => {
    api.fetchServices.mockResolvedValueOnce({ services: [{ name: "api", stack: "infra", repository_url: href }] });
    const wrapper = await mountPage();
    const link = wrapper.get(".service-repository-link");

    expect(link.text()).toBe(label);
    expect(link.attributes("href")).toBe(href);
    expect(link.find("svg").exists()).toBe(icon);
  });

  it.each([
    { running: 0, desired: 0, variant: "success" },
    { running: 0, desired: 3, variant: "error" },
    { running: 2, desired: 3, variant: "warning" },
    { running: 4, desired: 3, variant: "warning" },
  ])("reports replica health for $running / $desired", async ({ running, desired, variant }) => {
    api.fetchSwarmServices.mockResolvedValueOnce({ services: [{ ...liveAPI, replicas: { running, desired } }] });
    const wrapper = await mountPage();
    const desktopBadge = wrapper.get(".service-heading .service-replica-badge--desktop");
    const mobileBadge = wrapper.get(".service-metadata-header .service-replica-badge--mobile");
    for (const badge of [desktopBadge, mobileBadge]) {
      expect(badge.text()).toBe(`${running} / ${desired} replicas`);
      expect(badge.getComponent(AppStatusBadge).props("variant")).toBe(variant);
    }
  });

  it("copies the exact image reference and full label", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("isSecureContext", true);
    vi.stubGlobal("navigator", { clipboard: { writeText } });
    const wrapper = await mountPage();
    await wrapper.get('button[aria-label="Copy image reference"]').trigger("click");
    await wrapper.get(".service-labels-show").trigger("click");
    await wrapper.get('button[aria-label="Copy swarm-deploy.gitops label"]').trigger("click");
    expect(writeText.mock.calls).toEqual([[image], ["swarm-deploy.gitops=true"]]);
  });

  it("cancels Pause Sync without submitting the form", async () => {
    api.getServiceSyncPause.mockResolvedValue({ effective_paused: false });
    const wrapper = await mountPage();
    await wrapper.get(".app-action-menu-items button").trigger("click");
    await flushPromises();

    const dialog = wrapper.get('form[aria-labelledby="service-pause-title"]');
    expect(dialog.get('button[type="submit"]').text()).toBe("Pause");
    await dialog.get(".app-button--secondary").trigger("click");

    expect(wrapper.find('form[aria-labelledby="service-pause-title"]').exists()).toBe(false);
    expect(api.setServiceSyncPause).not.toHaveBeenCalled();
  });

  it("previews one label and opens all exact labels with Custom first", async () => {
    const wrapper = await mountPage();
    expect(wrapper.findAll(".service-label-token").map((item) => item.text())).toEqual(["team=platform"]);
    await wrapper.get(".service-labels-show").trigger("click");
    const labels = wrapper.get('.modal[aria-hidden="false"] [role="dialog"][aria-labelledby="service-labels-title"]');
    expect(labels.get("h2").text()).toBe("Service labels");
    expect(labels.findAll(".service-labels-group-header span")).toHaveLength(0);
    expect(labels.findAll("h3").map((item) => item.text())).toEqual(["Custom", "Docker", "Swarm Deploy"]);
    expect(labels.text()).toContain("com.docker.stack.namespace");
    expect(labels.text()).toContain("swarm-deploy.gitops");
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
    await flushPromises();
    expect(wrapper.find('.modal[aria-hidden="false"] [role="dialog"][aria-labelledby="service-labels-title"]').exists()).toBe(false);
  });

  it("links the attached network to its details page", async () => {
    const wrapper = await mountPage();
    const link = wrapper.findAll("a.service-entity").find((item) => item.text().includes("infra-overlay"));
    expect(link?.attributes("href")).toBe("/networks/overlay-id");
    expect(wrapper.find('[role="dialog"][aria-labelledby="network-details-title"]').exists()).toBe(false);
  });

  it("links an attached secret to its canonical details page", async () => {
    const wrapper = await mountPage();
    const link = wrapper.findAll("a.service-entity").find((item) => item.text().includes("api-token"))!;
    expect(link.attributes("href")).toBe("/secrets/api-token");
    await link.trigger("click");
    await flushPromises();
    expect(api.fetchSecretByName).toHaveBeenCalledExactlyOnceWith("api-token");
    expect(wrapper.get('table[aria-label="Secret summary"]').text()).toContain("api-token");
  });

  it("links to the Config page with the service mount path", async () => {
    const wrapper = await mountPage();
    const link = wrapper.findAll("a.service-entity").find((item) => item.text().includes("api-config"))!;
    expect(link.attributes("href")).toBe("/services/infra/api/configs/config-id?target=/etc/api.yaml");
    await link.trigger("click");
    await flushPromises();
    expect(wrapper.get('table[aria-label="Config details"]').text()).toContain("/etc/api.yaml");
    expect(wrapper.findAll('.modal[aria-hidden="false"] [role="dialog"]').some((dialog) => dialog.isVisible())).toBe(false);
  });

  it("shows eight hash characters without the algorithm prefix in deployment history", async () => {
    const wrapper = await mountPage();
    const history = wrapper.get('table[aria-label="Deployment history"]');
    const [current, older] = history.findAll("tbody tr");
    const digest = current!.get<HTMLButtonElement>(".service-image-digest");
    expect(digest.text()).toBe("12345678…");
    expect(digest.attributes("title")).toBe(imageDigest);
    expect(digest.attributes("aria-label")).toContain(imageDigest);
    expect(older!.find(".service-image-digest").exists()).toBe(false);
  });

  it("opens and copies the full verified image digest from its history row", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("isSecureContext", true);
    vi.stubGlobal("navigator", { clipboard: { writeText } });
    const wrapper = await mountPage();
    const digest = wrapper.get(".service-image-digest");
    await digest.trigger("click");
    expect(api.fetchDeployment).not.toHaveBeenCalled();
    const dialog = document.querySelector('[role="dialog"][aria-labelledby="service-image-digest-title"]');
    expect(dialog?.querySelector("code")?.textContent).toBe(imageDigest);
    dialog?.querySelector<HTMLButtonElement>('button[aria-label="Copy image digest"]')?.click();
    await flushPromises();
    expect(writeText).toHaveBeenCalledWith(imageDigest);
  });

  it("opens real Deployment details and shows the original status vocabulary", async () => {
    const wrapper = await mountPage();
    const history = wrapper.get('table[aria-label="Deployment history"]');
    expect(history.findAll("th").map((item) => item.text())).toEqual(["Version", "Status", "Date", "Details"]);
    expect(history.text()).toContain("Superseded");
    const revision = history.get(".service-application-revision");
    expect(revision.text()).toContain("abc12345");
    expect(revision.attributes("title")).toBe("abc123456789");
    expect(history.findAll(".service-application-revision")).toHaveLength(1);
    expect(wrapper.get(".service-deployments .app-panel-header").text()).toBe("Deployments");
    expect(wrapper.get(".service-deployments").text()).not.toMatch(/Current|Git sync healthy/);
    expect(history.find(".app-status-badge-dot").exists()).toBe(false);
    await history.get("tbody tr").trigger("click");
    await flushPromises();
    expect(api.fetchDeployment).toHaveBeenCalledExactlyOnceWith("latest");
    expect(wrapper.findAll('.modal[aria-hidden="false"] [role="dialog"]').some((dialog) => dialog.isVisible() && dialog.text().includes("Succeeded"))).toBe(true);
    await history.get('button[aria-label="Open deployment v2.3.0 details"]').trigger("click");
    expect(api.fetchDeployment).toHaveBeenLastCalledWith("older");
  });

  it("keeps the metadata visible when the live service cannot be loaded", async () => {
    api.fetchSwarmServices.mockRejectedValueOnce(new Error("Swarm unavailable"));
    const wrapper = await mountPage();
    expect(wrapper.get(".service-heading").text()).toContain("Unknown");
    expect(wrapper.get(".service-metadata").text()).toContain("Application");
    expect(wrapper.get('[role="status"]').text()).toBe("Swarm unavailable");
  });
});
