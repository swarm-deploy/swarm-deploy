import { expect, test } from "@playwright/test";

const time = "2026-12-25T17:44:00Z";
const stack = "payments-europe-west-production";
const repository = "repo.example.org/platform/73f6af4f-5507-4bfd-a91a-9b21ac28418f/prod3";
const responses = {
  alerts: { alerts: [
    { id: "1", status: "resolved", occurrences: 1, openedAt: time, updatedAt: time,
      kind: "messenger_unavailable", resourceType: "messenger", resourceId: "telegram",
      title: "Messenger unavailable", message: "Messenger connection failed" },
    { id: "2", status: "open", occurrences: 23, openedAt: time, updatedAt: time,
      kind: "git_repository_unavailable", resourceType: "git", resourceId: repository,
      title: "Git repository unavailable", message: "Git pull failed" },
  ] },
  events: { events: [
    { id: "1", created_at: time, type: "NodeDisconnected", severity: "warn", category: "swarm",
      message: "Swarm node is not ready" },
    { id: "2", created_at: time, type: "DeployFailed", severity: "error", category: "sync",
      message: `Service rollout failed for ${stack}` },
  ] },
  "events/filters": { stacks: [stack], services: [] },
  deployments: { deployments: [
    { id: "1", stack, status: "succeeded", commit: "abcdef012345", started_at: time },
  ] },
  "deployments/filters": { stacks: ["infra", stack], services: [] },
  cluster: { journal_enabled: true },
  nodes: { nodes: [] },
  services: { services: [] },
  "cluster/events": { events: [
    { id: "1", node_id: "worker-01", occurred_at: time, object_type: "container", action: "die",
      actor_name: "api.1", stack_name: stack, service_name: "api", severity: "critical",
      severity_reason: "container_exit_non_zero" },
  ] },
};

test.beforeEach(async ({ page }) => {
  await page.clock.setFixedTime(new Date("2026-12-26T09:00:00Z"));
  await page.route("**/api/v1/**", route => {
    const path = new URL(route.request().url()).pathname.slice("/api/v1/".length);
    return route.fulfill({ json: responses[path] ?? {} });
  });
  await page.route("**/*", async route => {
    if (route.request().resourceType() !== "document") return route.fallback();
    const response = await route.fetch();
    const config = '<script id="swarm-deploy-runtime-config" type="application/json">{"locale":"ru"}</script>';
    await route.fulfill({ response, body: (await response.text()).replace("<head>", "<head>" + config) });
  });
});

for (const width of [360, 1440]) {
  test.describe(`Activity at ${width}px`, () => {
    test.use({ viewport: { width, height: 900 } });

    for (const [name, path] of Object.entries({
      alerts: "/events?tab=alerts", events: "/events?tab=events",
      deployments: "/deployments", journal: "/cluster?tab=events",
    })) {
      test(name, async ({ page }) => {
        await page.goto(path);
        const table = page.getByRole("table");
        await expect(table).toBeVisible();
        // Chromium builds differ slightly at the edges of high-contrast glyphs.
        await expect(table).toHaveScreenshot(`${name}-${width}.png`, { maxDiffPixelRatio: 0.001 });
      });
    }

    for (const [name, path, label] of [
      ["resources", "/events?tab=alerts", "Фильтр алертов по ресурсу"],
      ["event-stacks", "/events?tab=events", "Фильтр событий по стеку"],
      ["stacks", "/deployments", "Фильтр развёртываний по стеку"],
    ]) {
      test(`${name} filter`, async ({ page }) => {
        await page.goto(path);
        await expect(page.getByRole("table")).toBeVisible();
        if (width === 360 && path.startsWith("/events")) {
          await page.getByRole("button", { name: /Фильтры/ }).click();
        }
        const trigger = page.getByLabel(label, { exact: true });
        await trigger.click();
        const search = page.getByRole("searchbox", { name: /Поиск (ресурсов|стеков)/ });
        await expect(search).toBeFocused();
        const menu = page.locator("details[open] > div").filter({ has: search });
        await expect(menu).toContainText(name === "resources" ? repository : stack);
        await expect(menu).toHaveScreenshot(`${name}-${width}.png`);
        if (width === 360) {
          const field = await trigger.boundingBox();
          await search.fill("missing");
          await expect(menu.getByRole("status")).toBeVisible();
          expect(await menu.boundingBox()).toMatchObject({ x: field.x, width: field.width });
        }
        await search.press("Escape");
        await expect(trigger).toBeFocused();
      });
    }
  });
}
