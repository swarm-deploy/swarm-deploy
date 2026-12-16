import { expect, it } from "vitest";
import en from "./en.json";
import ru from "./ru.json";

function catalogShape(value: Record<string, unknown>, path = ""): string[] {
  return Object.entries(value).flatMap(([key, child]) => {
    const fullKey = path ? `${path}.${key}` : key;
    if (typeof child !== "string") return catalogShape(child as Record<string, unknown>, fullKey);
    expect(child.trim(), fullKey).not.toBe("");
    return [`${fullKey} ${(child.match(/\{\w+\}/g) ?? []).sort().join(" ")}`];
  }).sort();
}

it("keeps all Cron keys and interpolation arguments in parity", () => {
  expect(catalogShape(en.cron)).toEqual(catalogShape(ru.cron));
});
