// @vitest-environment jsdom
import { cleanup, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";

import type { WorkItem, WorkPage } from "./api";
import { resumeCommand } from "./format";
import { renderApp } from "./testing";
import { compose, standings } from "./work-page";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const at = new Date(Date.now() - 60_000).toISOString();
const item = (id: string, over: Partial<WorkItem> = {}): WorkItem => ({ id, state: "in_progress", source: "claude", title: id, last_at: new Date(Date.now() - 3600_000).toISOString(), ...over });
const ask = item("job:j1", { state: "needs_you", source: "job", title: "Export", question: "Tabs?", asks: true });
const live = item("session:run", { running: true });
const STATES: Partial<WorkItem>[] = [{ state: "needs_you", question: "Merge?" }, { running: true }, {}, { state: "done" }, { state: "not_started" }, { state: "set_aside" }];

test("every item is on the page exactly once, with a page and without one", () => {
  const items = [ask, ...STATES.flatMap((s, n) => [item(`a${n}`, s), item(`b${n}`, s)])];
  const page: WorkPage = { at, lead: "Hello", parts: [{ text: "Two", items: ["a1", "b3"] }, { text: "Gone", items: ["nowhere", "a0"] }] };
  const now = items.map((i) => (i.id === "b3" ? { ...i, state: "set_aside" as const } : i));
  for (const p of [page, null]) {
    const { lines, moved, rest } = compose(now, p, standings(items));
    expect([...lines.flatMap((l) => l.items), ...moved, ...rest].map((i) => i.id).sort()).toEqual(items.map((i) => i.id).sort());
  }
});

test("an answered question goes quiet, and the next sentence takes the lead without a count", () => {
  const page: WorkPage = { at, lead: "One is stuck", parts: [{ text: "It wants tabs", items: [ask.id], open: true, replies: ["Yes"] }, { text: "One runs", items: [live.id] }] };
  const then = standings([ask, live]);
  expect(compose([ask, live], page, then)).toMatchObject({ lead: "One is stuck", lines: [{ text: "It wants tabs", replies: ["Yes"] }, { text: "One runs" }], moved: [] });
  const after = compose([{ ...ask, state: "in_progress", running: true, asks: false, question: "" }, live], page, then);
  expect(after).toMatchObject({ lead: "", lines: [{ text: "One runs" }], moved: [{ id: ask.id }], rest: [] });
});

test("a question that came after the page was written still shows", () => {
  const { lead, lines } = compose([{ ...ask, last_at: new Date().toISOString() }, live], { at, lead: "All quiet", parts: [{ text: "One runs", items: [live.id] }] }, standings([live]));
  expect([lead, ...lines.map((l) => l.text)]).toEqual(["", "One runs", "Tabs?"]);
});

test("the resume command quotes the folder", () => {
  expect(resumeCommand(item("session:abc", { dir: "/a/it's" }))).toBe("cd '/a/it'\\''s' && claude --resume abc");
});

test("a suggested answer and a typed one both go to the job", async () => {
  const { calls } = renderApp({ work: [ask], page: { at, lead: "One is stuck", parts: [{ text: "It wants tabs", items: [ask.id], open: true, replies: ["Use tabs"] }] } }, { place: "work" });
  await userEvent.click(await screen.findByRole("button", { name: "Use tabs" }));
  await waitFor(() => expect(calls).toContainEqual({ method: "POST", path: "/jobs/j1/answer", body: { text: "Use tabs", question: "Tabs?" } }));
  cleanup();
  const typed = renderApp({ work: [ask] }, { place: "work" });
  await userEvent.type(await screen.findByRole("textbox", { name: "Answer for Export" }), "no{Enter}");
  await waitFor(() => expect(typed.calls).toContainEqual({ method: "POST", path: "/jobs/j1/answer", body: { text: "no", question: "Tabs?" } }));
});

test("a refused answer stays in its field, beside the question the job asks now", async () => {
  renderApp({ work: [ask] }, { place: "work" });
  const daemon = globalThis.fetch;
  vi.stubGlobal("fetch", async (input: Request | string, init?: RequestInit) => {
    const url = typeof input === "string" ? input : input.url;
    if (url.endsWith("/answer")) return new Response("it asks something else", { status: 409 });
    if (!url.includes("/work?")) return daemon(input, init);
    return Response.json({ items: [{ ...ask, question: "Spaces?" }], page: null });
  });
  await userEvent.type(await screen.findByRole("textbox", { name: "Answer for Export" }), "no{Enter}");
  expect(await screen.findByText("Spaces?")).toBeTruthy();
  expect(screen.getByRole<HTMLInputElement>("textbox", { name: "Answer for Export" }).value).toBe("no");
  expect(await screen.findByText(/nothing was sent/)).toBeTruthy();
});

test("an offer starts its job", async () => {
  const { calls } = renderApp({ work: [live], page: { at, lead: "Quiet", parts: [{ text: "I can draft it", items: [], offer: { label: "Draft it", goal: "Draft the note", dir: "/a" } }] } }, { place: "work" });
  await userEvent.click(await screen.findByRole("button", { name: "Draft it" }));
  await waitFor(() => expect(calls).toContainEqual({ method: "POST", path: "/code", body: { goal: "Draft the note", dir: "/a" } }));
});

test("setting a question aside can be undone", async () => {
  const { calls } = renderApp({ work: [ask] }, { place: "work" });
  await userEvent.click(await screen.findByRole("button", { name: "Tabs?" }));
  await userEvent.click(await screen.findByRole("button", { name: "Set aside: Export" }));
  await userEvent.click(await screen.findByRole("button", { name: "Undo" }));
  await waitFor(() => expect(calls.filter((c) => c.path === "/work/job%3Aj1/mark").map((c) => c.body)).toEqual([{ mark: "hidden" }, { mark: "" }]));
  expect(await screen.findByRole("textbox", { name: "Answer for Export" })).toBeTruthy();
});
