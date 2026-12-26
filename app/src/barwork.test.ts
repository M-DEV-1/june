/** @vitest-environment jsdom */
import { describe, expect, it } from "vitest";
import { close, isClosed, jobMoved, jobOf, jobsOn, type Job } from "./barwork";

const run = (events: [string, string][]) => events.reduce<Job[]>((jobs, [id, state]) => jobMoved(jobs, { id, state }), []);

describe("the bar's jobs", () => {
  it("keeps a finished job beside running ones and clears once nothing is under way", () => {
    const both: [string, string][] = [["a", "running"], ["b", "queued"], ["a", "done"]];
    expect(run(both).map((j) => j.state)).toEqual(["done", "queued"]);
    expect(run([...both, ["b", "done"]])).toEqual([]);
    expect(run([["a", "running"], ["a", "stuck"]])).toEqual([]);
    expect(run([["a", "done"]])).toEqual([]);
  });

  it("counts each progress event and nothing else", () => {
    expect(run([["a", "running"], ["a", "running"], ["a", "running"]])[0].moves).toBe(3);
  });

  it("names a job the same way from the work list and from its events", () => {
    const [listed] = jobsOn([{ id: "job:a", state: "in_progress", source: "job", title: "Export" }, { id: "session:x", state: "in_progress", source: "session" }]);
    expect(jobMoved([listed], { id: "a", state: "running", goal: "Export" })).toEqual([{ ...listed, moves: 1 }]);
  });
});

describe("a closed question", () => {
  const ask = { id: "job:a", title: "Fix login", question: "Change the schema?", dir: "" };

  it("stays closed until there is a new one", () => {
    expect(isClosed(ask)).toBe(false);
    close(ask);
    expect(isClosed(ask)).toBe(true);
    expect(isClosed({ ...ask, question: "Push it?" })).toBe(false);
    expect(jobOf(ask)).toBe("a");
  });
});
