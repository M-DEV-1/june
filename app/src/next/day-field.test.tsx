// @vitest-environment jsdom
/** The day picture under a moving pointer: it is drawn again only when another hill is pointed at. */

import { act, fireEvent, render } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";

import { DayField } from "./day-field";

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

it("draws nothing for a pointer that moves about, and one hill when the pointer stays on it", () => {
  vi.useFakeTimers({ now: new Date(2026, 5, 10, 18, 0) });
  const fill = vi.fn();
  const pen = { fill, clearRect: vi.fn(), setTransform: vi.fn(), beginPath: vi.fn(), arc: vi.fn() };
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue(pen as unknown as null);
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 0, 960, 480));
  const work = (hour: number, goal: string) => Array.from({ length: 12 }, (_, n) => ({ at: new Date(2026, 5, 10, hour, n * 10).toISOString(), seen: 9, goal }));
  const goals = [
    { id: "a", name: "Tide tables" },
    { id: "b", name: "Lamp shop" },
  ];
  const onPick = vi.fn();
  const { container } = render(<DayField day={[{ date: "2026-06-10", stretches: [...work(8, "a"), ...work(14, "b")] }]} goals={goals} waits={[]} onPick={onPick} onFront={vi.fn()} onMore={vi.fn()} />);
  act(() => void vi.advanceTimersByTime(100));
  expect(fill).toHaveBeenCalled();
  const [field, words] = [container.firstElementChild!, container.querySelector("p")!];
  /** The pointer at an hour of the day and a height, and how many dots were drawn once it had been there for a time. */
  const at = (hour: number, y: number, ms: number) => {
    fill.mockClear();
    fireEvent(field, new MouseEvent("pointermove", { bubbles: true, clientX: ((hour - 6) / 18) * 960, clientY: y }));
    vi.advanceTimersByTime(ms);
    return fill.mock.calls.length;
  };
  const [sky, hill] = [20, 400];
  for (let hour = 7; hour < 24; hour++) expect(at(hour, sky, 200)).toBe(0);
  // Passed over quickly, the hills draw nothing either.
  for (let hour = 6.5; hour < 17; hour += 0.5) expect(at(hour, hill, 10)).toBe(0);
  expect(at(12, sky, 200)).toBe(0);
  expect(at(9, hill, 200)).toBeGreaterThan(0);
  expect(words.textContent).toBe("Tide tables");
  for (const hour of [8.8, 9.1, 9.3]) expect(at(hour, hill, 200)).toBe(0);
  expect(at(15, hill, 200)).toBeGreaterThan(0);
  expect(words.textContent).toBe("Lamp shop");
  // A press counts at once, however short the pointer was there.
  at(9, hill, 0);
  fireEvent.click(field, { clientX: (3 / 18) * 960, clientY: hill });
  expect(onPick).toHaveBeenCalledWith("a");
  // The ground hours away from a goal's work is not its hill.
  fireEvent.click(field, { clientX: (15 / 18) * 960, clientY: 440 });
  expect(onPick).toHaveBeenCalledTimes(1);
  // A pointer that leaves the window takes the light and the name with it.
  at(15, hill, 200);
  expect(words.style.opacity).toBe("1");
  fireEvent.pointerLeave(document.documentElement);
  expect(words.style.opacity).toBe("0");
});
