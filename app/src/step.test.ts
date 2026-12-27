import { expect, test, vi } from "vitest";

import { stageLacks, stepPress, stepStage, stepTell, type StepPart } from "./step";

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
  const post = vi.fn(async () => ({ status: 202, text: "" }));
  expect(await Promise.all([stepPress(p.item, "Draft the note", post), stepPress(p.item, "Draft the note", post)])).toEqual(["", ""]);
  expect(post).toHaveBeenCalledTimes(1);
  expect(post).toHaveBeenCalledWith(`/work/${encodeURIComponent(p.item)}/step`, { label: "Draft the note" });
  expect(stepStage(p)?.at).toBe("running");
  expect(stepStage({ ...p, offer: null, step_state: "running" })).toEqual({ at: "running", label: "Draft the note" });
  expect(stepStage({ ...p, step_state: "failed" })?.at).toBe("failed");
  expect(stepStage(p)?.at).toBe("offer");
});

test("a step that runs already or has changed is no failure and shows what the page says, and one that could not start is offered again", async () => {
  const changed = part();
  expect(await stepPress(changed.item, "x", async () => ({ status: 409, text: "that step is running or already done" }))).toBe("");
  expect(stepStage(changed)?.at).toBe("offer");
  const why = "Update it, then try again.";
  for (const [status, text, says] of [[404, "no step", "There is nothing left to do on that."], [500, why, why], [0, "", "June did not answer, so nothing was started."]] as const) {
    const p = part();
    expect(await stepPress(p.item, "x", async () => (status ? { status, text } : Promise.reject(new Error("down"))))).toBe(says);
    expect(stepStage(p)?.at).toBe("offer");
  }
});

const lacking = { label: "Draft the reply", text: "", note: "I need the date of the walk-through.", at: "" };

test("a step that lacks something is told what is missing and runs again in its place, and the words come back with the reason when it is not taken", async () => {
  const part = { item: "task:1", ready: lacking };
  expect(stageLacks(stepStage(part))).toBe(true);
  expect(stageLacks(stepStage({ item: "task:2", ready: { ...lacking, text: "Thursday at ten." } }))).toBe(false);
  const sent: unknown[] = [];
  const answers = (status: number, text = "") => async (path: string, body: unknown) => (sent.push([path, body]), { status, text });
  expect(await stepTell("task:1", lacking, "Thursday", answers(404))).toBe("June could not take that.");
  expect(await stepTell("task:1", lacking, "hunter2", answers(422, "That looks like a password, so it was not passed on."))).toBe("That looks like a password, so it was not passed on.");
  expect(await stepTell("task:1", lacking, "Thursday", answers(500))).toBe("June could not do that.");
  expect(await stepTell("task:1", lacking, "Thursday", answers(409))).toBe("June is already on it, so that was not added.");
  expect(stepStage(part)?.at).toBe("ready");
  expect(await stepTell("task:1", lacking, "Thursday", answers(202))).toBe("");
  expect(sent[4]).toEqual(["/work/task%3A1/step", { label: "Draft the reply", told: "Thursday" }]);
  // What it made before is still on the page, and the step shows as running over it.
  expect(stepStage(part)).toEqual({ at: "running", label: "Draft the reply" });
  // What it made since shows at once, however soon it came.
  const made = { ...lacking, text: "Thursday at ten.", at: "2026-01-01T10:00:00Z" };
  expect(stepStage({ ...part, ready: made })).toEqual({ at: "ready", ready: made });
  // So does why it failed, which the daemon puts ahead of the same note.
  const broke = { ...lacking, note: `The model did not answer in time. ${lacking.note}` };
  expect(stepStage({ ...part, ready: broke })).toEqual({ at: "ready", ready: broke });
});
