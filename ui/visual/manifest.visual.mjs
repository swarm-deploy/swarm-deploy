import { expect, test } from "@playwright/test";

test("the stack card Compare action opens the dialog and copies the active manifest", async ({ page }) => {
  const desired = "services:\n  api:\n    image: api:2\n" + "\n".repeat(60) + " ".repeat(160) + "# end\n";
  const live = "services:\n  api:\n    image: api:1\n";
  const responses = {
    stacks: { stacks: [{ name: "infra", compose_file: "infra.yaml", status: { synced: 1, out_of_synced: 0 } }] },
    services: { services: [] },
    deployments: { deployments: [] },
    alerts: { alerts: [] },
    recommendations: { recommendations: [] },
    "stacks/infra/manifestos": { desired, live },
  };
  await page.route("**/api/v1/**", route => {
    const path = new URL(route.request().url()).pathname.slice("/api/v1/".length);
    return route.fulfill({ json: responses[path] ?? {} });
  });
  await page.addInitScript(() => {
    Object.defineProperty(navigator, "clipboard", { value: { writeText: async text => { window.copied = text; } } });
  });

  await page.goto("/");
  // A full-card link also covers the footer unless the action receives pointer events.
  await page.getByRole("button", { name: "Compare state" }).click();
  const dialog = page.getByRole("dialog", { name: "Stack state comparison" });
  const copy = dialog.getByRole("button", { name: "Copy", exact: true });
  await page.setViewportSize({ width: 360, height: 800 });
  await expect(copy).toBeInViewport({ ratio: 1 });
  const initialPosition = await copy.boundingBox();
  const panel = await dialog.getByRole("tabpanel").boundingBox();
  expect(initialPosition.y + initialPosition.height).toBeLessThanOrEqual(panel.y);
  await dialog.getByText("# end", { exact: true }).scrollIntoViewIfNeeded();
  await expect(copy).toBeInViewport({ ratio: 1 });
  expect(await copy.boundingBox()).toEqual(initialPosition);
  await copy.click();
  await expect.poll(() => page.evaluate(() => window.copied)).toBe(desired);
  await dialog.getByRole("tab", { name: "Live" }).click();
  await copy.click();
  await expect.poll(() => page.evaluate(() => window.copied)).toBe(live);
});
