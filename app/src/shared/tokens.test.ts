import { readFileSync, readdirSync } from "node:fs";
import { expect, test } from "vitest";

// A dot colour that is asked for and not there draws black, so every one a window reads by name must stand in both themes.
test("every dot colour that is drawn is there in light and dark", () => {
  const src = new URL("../", import.meta.url);
  const themes = [...readFileSync(new URL("tokens.css", import.meta.url), "utf8").matchAll(/^.*\{ --px-.*$/gm)].map(([line]) => [...line.matchAll(/--px-([a-z]+):/g)].map((m) => m[1]));
  const files = readdirSync(src, { recursive: true, encoding: "utf8" }).filter((f) => /\.(tsx?|css)$/.test(f) && !/tokens\.|\.test\./.test(f));
  const code = files.map((f) => readFileSync(new URL(f, src), "utf8")).join("\n");
  const listed = [...code.matchAll(/\[((?:"[a-z]+",? ?)+)\]\.map\(\(q\) => \[q, style\.getPropertyValue/g)].flatMap((m) => [...m[1].matchAll(/[a-z]+/g)].map((q) => q[0]));
  const typed = [...(code.match(/type Ink = ([^;]+);/)?.[1] ?? "").matchAll(/[a-z]+/g)].map((q) => q[0]);
  const named = [...code.matchAll(/--px-([a-z]+)/g)].map((m) => m[1]);
  expect(themes.length).toBe(2);
  expect(listed.length && typed.length).toBeTruthy();
  for (const theme of themes) expect(theme).toEqual(expect.arrayContaining([...listed, ...typed, ...named]));
});
