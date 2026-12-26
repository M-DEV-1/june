import { readFileSync } from "node:fs";
import { expect, test } from "vitest";

test("the window's first frame has the two background colours of the theme", () => {
  const page = readFileSync(new URL("../../next.html", import.meta.url), "utf8");
  const tokens = readFileSync(new URL("../shared/tokens.css", import.meta.url), "utf8");
  const backgrounds = [...tokens.matchAll(/--background: (#[0-9a-f]{6});/g)].map((m) => m[1]);
  expect(backgrounds.length).toBe(2);
  expect([...page.matchAll(/html:not\(\[data-theme\]\) \{ background: (#[0-9a-f]{6}); \}/g)].map((m) => m[1])).toEqual(backgrounds);
});
