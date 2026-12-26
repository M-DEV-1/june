/** @vitest-environment jsdom */
import { describe, expect, it } from "vitest";
import { jobMoved, jobOf, jobsOn, needs, toRead, type Job } from "./barwork";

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

describe("what needs the owner", () => {
  it("is the page's list, in its order, with June's line, and nothing she has no line for", () => {
    const rows = [{ id: "job:a", state: "needs_you", source: "job", question: "Ship it?", asks: true }, { id: "draft:1", state: "needs_you", source: "draft", draft: "Yes" }, { id: "job:b", state: "needs_you", source: "job", asks: true }];
    const page = { needs: ["draft:1", "job:b", "job:a"], parts: [{ item: "job:a", text: "The login fix can ship" }, { item: "draft:1", text: "Ines gets a yes" }, { item: "job:b", text: "" }] };
    expect(needs(rows, page).map((n) => [n.id, n.line])).toEqual([["draft:1", "Ines gets a yes"], ["job:a", "The login fix can ship"]]);
    expect(jobOf(needs(rows, page)[1])).toBe("a");
  });
});

it("something is there to read when June made a text or a prepared reply still waits", () => {
  const row = (over: object) => ({ id: "draft:1", state: "needs_you", source: "draft", ...over });
  expect(toRead([], null)).toBe(false);
  expect(toRead([row({})], { parts: [{ ready: null }] })).toBe(false);
  expect(toRead([row({ draft: "Hello" })], null)).toBe(true);
  expect(toRead([row({ draft: "Hello", state: "done" })], { parts: null })).toBe(false);
  expect(toRead([], { parts: [{}, { ready: { text: "A review" } }] })).toBe(true);
});
