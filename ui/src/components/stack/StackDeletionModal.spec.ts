import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";

import { i18n, t } from "../../i18n";
import StackDeletionModal from "./StackDeletionModal.vue";

const plan = {
  stack: "monitoring", status: "pending", id: "request", fingerprint: "reviewed",
  resources: [], blockers: [], files: [], urls: [],
};
const path = "/api/v1/stacks/monitoring/deletion";
const fetchPlan = vi.fn();

async function open(data: object, requestId = "request") {
  vi.stubGlobal("fetch", fetchPlan.mockResolvedValueOnce(Response.json(data)));
  const wrapper = mount(StackDeletionModal, {
    props: { stack: "monitoring", requestId },
    global: { plugins: [i18n] },
  });
  await flushPromises();
  return wrapper;
}

afterEach(() => {
  vi.unstubAllGlobals();
  fetchPlan.mockReset();
});

describe("Stack deletion", () => {
  it("publishes only the Git change and shows the branch on a partial failure", async () => {
    const preview = { ...plan, id: "", status: "preview", files: ["stacks.yml"], can_open_pr: true };
    const dialog = await open(preview, "");
    expect(dialog.text()).toContain("stacks.yml");
    fetchPlan.mockResolvedValueOnce(Response.json({
      ...preview, status: "published", branch: "proposal", last_error: "pr_failed",
    }));
    await dialog.get("footer button:last-child").trigger("click");
    await flushPromises();
    expect(fetchPlan).toHaveBeenLastCalledWith(path, expect.objectContaining({
      method: "POST", body: JSON.stringify({ action: "pull_request", fingerprint: "reviewed" }),
    }));
    expect(dialog.text()).toContain("proposal");
    expect(dialog.text()).toContain(t("deletion.pr_failed"));
    expect(dialog.findAll("footer button")).toHaveLength(1);
    dialog.unmount();
  });

  it("requires another review when a live plan changes", async () => {
    const dialog = await open(plan);
    expect(fetchPlan).toHaveBeenCalledWith(path + "/request", undefined);
    expect(dialog.findAll("footer button")).toHaveLength(3);
    fetchPlan.mockResolvedValueOnce(Response.json({}, { status: 409 }));
    await dialog.get("footer button:last-child").trigger("click");
    await flushPromises();
    expect(fetchPlan).toHaveBeenLastCalledWith(path + "/request", expect.objectContaining({
      method: "POST", body: JSON.stringify({ action: "confirm", fingerprint: "reviewed" }),
    }));
    expect(dialog.get("[role=alert]").text()).toBe(t("deletion.stale"));
    expect(dialog.get("footer button:last-child").text()).toBe(t("deletion.refresh"));
    expect(dialog.emitted("changed")).toBeUndefined();
    dialog.unmount();
  });

  it("blocks removal of paused targets and closes without a decision", async () => {
    const dialog = await open({ ...plan, blockers: ["paused"] });
    expect(dialog.get("footer button:last-child").attributes("disabled")).toBeDefined();
    await dialog.get("footer button").trigger("click");
    expect(dialog.emitted("close")).toHaveLength(1);
    expect(fetchPlan).toHaveBeenCalledTimes(1);
    dialog.unmount();
  });
});
