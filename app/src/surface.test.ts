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
  size(86, 16);
  createSurface(el, sheet, false, () => widths.push(parseInt(el.style.width)));
  resized();
  size(438, 46);
  resized();
  for (let i = 1; i <= 36; i++) frame((i * 1000) / 60);
  expect(Math.max(...widths) - 438).toBeGreaterThan(30);
  expect(Math.max(...widths) - 438).toBeLessThan(45);
  expect([el.style.width, el.style.height]).toEqual(["438px", "46px"]);
  expect(widths.length).toBeGreaterThan(20);
  vi.unstubAllGlobals();
});
