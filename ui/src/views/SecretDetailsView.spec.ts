import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";

import { ApiError } from "../api/client";
import { fetchSecretByName } from "../api/secrets";
import SecretDetailsView from "./SecretDetailsView.vue";

vi.mock("../api/secrets", () => ({ fetchSecretByName: vi.fn() }));

function testRouter() {
  const blank = { template: "<div />" };
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: "/secrets", name: "secrets", component: blank },
      { path: "/secrets/:secret", name: "secret-details", component: SecretDetailsView },
      { path: "/services/:stack/:service", name: "service-details", component: blank },
      { path: "/stacks/:stack", name: "stack-details", component: blank },
    ],
  });
}

async function render(path = "/secrets/db-password") {
  const router = testRouter();
  await router.push(path);
  const wrapper = mount({ template: "<RouterView />" }, { global: { plugins: [router] } });
  await flushPromises();
  return { router, wrapper };
}

describe("SecretDetailsView", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(fetchSecretByName).mockResolvedValue({
      id: "secret-id",
      name: "db-password",
      version_id: 4,
      created_at: "2026-09-29T00:00:00Z",
      updated_at: "2026-09-30T00:00:00Z",
      driver: "vault",
      labels: { description: "Database password", owner: "platform", team: "payments" },
      external: { path: "production/database", version_id: "12" },
      used_by: [{ stack: "payments", service: "api", target: "/run/secrets/db-password" }],
    });
  });

  it("renders secret metadata with a link to Secrets", async () => {
    const { router, wrapper } = await render();

    expect(fetchSecretByName).toHaveBeenCalledExactlyOnceWith("db-password");
    expect(router.currentRoute.value.fullPath).toBe("/secrets/db-password");
    const secretsLink = wrapper.get('a[href="/secrets"]');
    expect(secretsLink.text()).toBe("Secrets");
    expect(wrapper.find(".secret-metadata > .app-panel-header").exists()).toBe(false);
    const summary = wrapper.get('table[aria-label="Secret summary"]');
    for (const value of [
      "secret-id", "db-password", "Database password", "vault", "production/database", "12",
    ]) {
      expect(summary.text()).toContain(value);
    }
  });

  it("shows one label in metadata and all labels in the details dialog", async () => {
    const { wrapper } = await render();

    expect(wrapper.get(".secret-label-token").text()).toContain("team=payments");
    expect(wrapper.get(".modal").classes()).toContain("hidden");
    expect(wrapper.get(".modal").attributes("aria-hidden")).toBe("true");

    await wrapper.get(".secret-labels-show").trigger("click");

    expect(wrapper.get(".modal").classes()).not.toContain("hidden");
    expect(wrapper.get(".modal").attributes("aria-hidden")).toBe("false");
    expect(wrapper.get(".secret-labels-group-header").text()).toBe("Custom");
    expect(wrapper.get(".secret-labels-list").text()).toContain("ownerplatform");
    expect(wrapper.get(".secret-labels-list").text()).toContain("teampayments");
  });

  it("renders service usage as a table with service and stack links", async () => {
    const { router, wrapper } = await render();

    const usage = wrapper.get('table[aria-label="Used by services"]');
    expect(usage.text()).toContain("api");
    expect(usage.text()).toContain("payments");
    expect(usage.text()).toContain("/run/secrets/db-password");
    expect(usage.get(".secret-service-name a").attributes("href")).toBe("/services/payments/api");
    expect(usage.get(".secret-service-stack a").attributes("href")).toBe("/stacks/payments");

    await usage.get(".secret-service-name a").trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe("/services/payments/api");
  });

  it("renders an explicit empty state for an unused secret", async () => {
    vi.mocked(fetchSecretByName).mockResolvedValueOnce({
      id: "secret-id",
      name: "db-password",
      version_id: 1,
      created_at: "2026-09-29T00:00:00Z",
      updated_at: "2026-09-29T00:00:00Z",
      used_by: [],
    });
    const { wrapper } = await render();

    expect(wrapper.text()).toContain("Not used by any service");
    expect(wrapper.find(".secret-services-table").exists()).toBe(false);
  });

  it("keeps the loading state visible until the request completes", async () => {
    let resolveRequest!: (value: Awaited<ReturnType<typeof fetchSecretByName>>) => void;
    vi.mocked(fetchSecretByName).mockReturnValueOnce(new Promise((resolve) => { resolveRequest = resolve; }));
    const router = testRouter();
    await router.push("/secrets/db-password");
    const wrapper = mount({ template: "<RouterView />" }, { global: { plugins: [router] } });

    expect(wrapper.text()).toContain("Loading secret details");
    resolveRequest({
      id: "secret-id",
      name: "db-password",
      version_id: 1,
      created_at: "2026-09-29T00:00:00Z",
      updated_at: "2026-09-29T00:00:00Z",
    });
    await flushPromises();

    expect(wrapper.find('table[aria-label="Secret summary"]').exists()).toBe(true);
  });

  it("renders an unavailable state for a missing secret", async () => {
    vi.mocked(fetchSecretByName).mockRejectedValueOnce(new ApiError("not found", 404));
    const { wrapper } = await render("/secrets/removed-secret");

    expect(wrapper.get('[role="alert"]').text()).toContain("Secret removed-secret is unavailable or no longer exists");
  });

  it("renders request failures without replacing the route", async () => {
    vi.mocked(fetchSecretByName).mockRejectedValueOnce(new ApiError("service unavailable", 503));
    const { router, wrapper } = await render();

    expect(wrapper.get('[role="alert"]').text()).toContain("Failed to load secret details: service unavailable");
    expect(router.currentRoute.value.fullPath).toBe("/secrets/db-password");
  });
});
