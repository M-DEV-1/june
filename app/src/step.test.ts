import { expect, test, vi } from "vitest";

import { stepBegun, stepPress, type Offer, type StepHands } from "./step";

const hands = (over: Partial<StepHands> = {}): StepHands => ({ job: vi.fn(async () => true), ask: vi.fn(async () => "A note"), open: vi.fn(async () => true), ...over });
const offer = (kind: string, goal = `goal ${Math.random()}`): Offer => ({ kind, label: "Do it", goal, dir: "/p" });

test("each kind does its own thing, and a kind this build does not know has no press", async () => {
  const h = hands();
  expect(await stepPress(offer("job", "g"), "i", h)!()).toEqual({ ok: true });
  expect(h.job).toHaveBeenCalledWith("g", "/p");
  expect(await stepPress(offer("ask", "q"), "i", h)!()).toEqual({ ok: true, text: "A note" });
  expect(h.ask).toHaveBeenCalledWith("q", "i");
  expect(await stepPress(offer("open"), "i", h)!()).toEqual({ ok: true });
  expect(h.open).toHaveBeenCalledWith("i");
  for (const kind of ["", "send", "constructor"]) expect(stepPress(offer(kind), "i", h)).toBeUndefined();
});

test("two presses start one step, and it is begun for a page written anew", async () => {
  const h = hands();
  const o = offer("job");
  const ends = await Promise.all([stepPress(o, "i", h)!(), stepPress({ ...o }, "i", h)!()]);
  expect(ends).toEqual([{ ok: true }, { ok: true }]);
  expect(h.job).toHaveBeenCalledTimes(1);
  expect(stepBegun({ ...o }, "i")).toBe(true);
  expect(stepBegun(o, "another item")).toBe(false);
});

test("a step that failed or threw can be pressed again", async () => {
  for (const ask of [async () => undefined, async () => Promise.reject(new Error("down"))]) {
    const h = hands({ ask: vi.fn(ask) });
    const o = offer("ask");
    expect(await stepPress(o, "i", h)!()).toMatchObject({ ok: false });
    expect(stepBegun(o, "i")).toBe(false);
    await stepPress(o, "i", h)!();
    expect(h.ask).toHaveBeenCalledTimes(2);
  }
});
