import { expect, test, vi } from "vitest";

import { stepPress, stepStage, type StepPart } from "./step";

const offer = { kind: "ask", label: "Draft the note", goal: "g", dir: "" };
let n = 0;
const part = (over: Partial<StepPart> = {}): StepPart => ({ item: `job:${n++}`, offer, ...over });

test("a part's step is offered, running, failed with its sentence, or ready, and a part without one has none", () => {
  expect(stepStage(part())).toEqual({ at: "offer", label: "Draft the note", goal: "g" });
  expect(stepStage(part({ offer: null, step_state: "running" }))).toEqual({ at: "running", label: "" });
  expect(stepStage(part({ step_state: "failed", step_note: "The model did not answer." }))).toEqual({ at: "failed", label: "Draft the note", says: "The model did not answer." });
  const ready = { label: "Note to Olu", text: "Hello", note: "Short.", at: "" };
  expect(stepStage(part({ offer: null, ready }))).toEqual({ at: "ready", ready });
  expect(stepStage(part({ offer: null }))).toBeUndefined();
});

test("two presses start one step, which counts as running until the page speaks", async () => {
  const p = part();
  const post = vi.fn(async () => 202);
  expect(await Promise.all([stepPress(p.item, "Draft the note", post), stepPress(p.item, "Draft the note", post)])).toEqual([true, true]);
  expect(post).toHaveBeenCalledTimes(1);
  expect(post).toHaveBeenCalledWith(`/work/${encodeURIComponent(p.item)}/step`, { label: "Draft the note" });
  expect(stepStage(p)?.at).toBe("running");
  expect(stepStage({ ...p, offer: null, step_state: "running" })).toEqual({ at: "running", label: "Draft the note" });
  expect(stepStage({ ...p, step_state: "failed" })?.at).toBe("failed");
  expect(stepStage(p)?.at).toBe("offer");
});

test("a step that runs already or has changed is no failure and shows what the page says, and one that could not start is offered again", async () => {
  const changed = part();
  expect(await stepPress(changed.item, "x", async () => 409)).toBe(true);
  expect(stepStage(changed)?.at).toBe("offer");
  for (const post of [async () => 404, async () => 500, async () => Promise.reject(new Error("down"))]) {
    const p = part();
    expect(await stepPress(p.item, "x", post)).toBe(false);
    expect(stepStage(p)?.at).toBe("offer");
  }
});
