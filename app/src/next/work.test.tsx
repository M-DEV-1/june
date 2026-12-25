// @vitest-environment jsdom
import { cleanup, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";

import type { WorkItem } from "./api";
import { resumeCommand, workSections } from "./format";
import { renderApp } from "./testing";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const now = new Date();
const ago = (ms: number) => new Date(now.getTime() - ms).toISOString();
const item = (id: string, over: Partial<WorkItem> = {}): WorkItem => ({ id, state: "in_progress", source: "claude", title: id, last_at: ago(0), ...over });

test("running rows lead, the rest run newest first, and Done is today's unless asked", () => {
  const items = [item("old", { last_at: ago(9000) }), item("new", { last_at: ago(10) }), item("live", { running: true, last_at: ago(99000) }), item("then", { state: "done", last_at: ago(3 * 86400000) })];
  expect(workSections(items, now).in_progress.map((i) => i.id)).toEqual(["live", "new", "old"]);
  expect(workSections(items, now).done).toEqual([]);
  expect(workSections(items, now, true).done).toHaveLength(1);
});

test("the resume command quotes the folder", () => {
  expect(resumeCommand(item("session:abc", { dir: "/a/it's" }))).toBe("cd '/a/it'\\''s' && claude --resume abc");
});

test("only a June job that asks is answered in place", async () => {
  const work = [item("job:j1", { state: "needs_you", source: "job", question: "Tabs?", asks: true }), item("job:j2", { state: "needs_you", source: "job", question: "This job failed: no disk" }), item("session:s1", { state: "needs_you", question: "Merge?" })];
  const { calls } = renderApp({ work }, { place: "work" });
  const fields = await screen.findAllByRole("textbox", { name: /^Answer for/ });
  expect(fields).toHaveLength(1);
  expect(screen.getByRole("button", { name: "Copy resume command" })).toBeTruthy();
  await userEvent.type(fields[0], "yes{Enter}");
  await waitFor(() => expect(calls).toContainEqual({ method: "POST", path: "/code/j1/answer", body: { text: "yes" } }));
});

test("hiding a row can be undone", async () => {
  const { calls } = renderApp({ work: [item("task:1", { state: "not_started", source: "task", title: "Ship it" })] }, { place: "work" });
  await userEvent.click(await screen.findByRole("button", { name: "Hide Ship it" }));
  await userEvent.click(await screen.findByRole("button", { name: "Undo" }));
  await waitFor(() => expect(calls.filter((c) => c.path === "/work/task%3A1/mark").map((c) => c.body)).toEqual([{ mark: "hidden" }, { mark: "" }]));
  expect(await screen.findByRole("button", { name: "Hide Ship it" })).toBeTruthy();
});
