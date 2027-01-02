/** @vitest-environment jsdom */
import { expect, it, vi } from "vitest";

import { createSurface } from "./surface";

it("stretches a little past its new size and settles within half a second, telling every step", () => {
  let frame: (now: number) => void = () => {};
  let resized = () => {};
  vi.stubGlobal("requestAnimationFrame", (run: typeof frame) => ((frame = run), 1));
  vi.stubGlobal("ResizeObserver", class { constructor(run: () => void) { resized = run; } observe() {} disconnect() {} });
  const el = document.createElement("div");
  const sheet = document.createElement("div");
  const size = (w: number, h: number) => Object.entries({ offsetWidth: w, offsetHeight: h }).forEach(([k, value]) => Object.defineProperty(sheet, k, { value, configurable: true }));
  const widths: number[] = [];
  size(68, 14);
  createSurface(el, sheet, false, () => widths.push(parseInt(el.style.width)));
  resized();
  size(384, 36);
  resized();
  for (let i = 1; i <= 36; i++) frame((i * 1000) / 60);
  expect(Math.max(...widths) - 384).toBeGreaterThan(2);
  expect(Math.max(...widths) - 384).toBeLessThan(12);
  expect([el.style.width, el.style.height]).toEqual(["384px", "36px"]);
  expect(widths.length).toBeGreaterThan(20);
  const heights: number[] = [];
  size(68, 14);
  resized();
  for (let i = 40; i <= 100; i++) (frame((i * 1000) / 60), heights.push(parseInt(el.style.height)));
  expect([Math.min(...heights), heights.pop()]).toEqual([14, 14]);
  vi.unstubAllGlobals();
});
