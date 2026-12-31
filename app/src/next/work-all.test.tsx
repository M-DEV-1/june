// @vitest-environment jsdom
import { cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";

import type { Task, WorkItem, WorkState } from "./api";
import { workId } from "./format";
import { renderApp } from "./testing";
import { grouped } from "./work-all";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const when = new Date().toISOString();
const item = (id: string, over: Partial<WorkItem> = {}): WorkItem => ({ id, state: "in_progress", source: "session", title: id, last_at: when, ...over });
const task = (id: string, over: Partial<Task> = {}): Task => ({ id, title: `Task ${id}`, source: id.startsWith("task-") ? "you" : "noticed", when, done: false, conversation_id: "", detail: "Budget review", owner: "me", ...over });

test("every item stands in exactly one part of the list, whatever its kind, state and owner", () => {
  const states: WorkState[] = ["needs_you", "in_progress", "done", "not_started", "set_aside"];
  const items = (["session", "job", "draft", "chat", "review"] as const).flatMap((source) => states.flatMap((state) => [0, 1].map((n) => item(`${source}:${state}${n}`, { source, state, dir: n ? "/code/tide" : undefined }))));
  const tasks = (["me", "them", "unclear"] as const).flatMap((owner, n) => [task(`task-${n}`, { owner }), task(`${n}`, { owner }), task(`task-1${n}`, { owner, done: true })]);
  // Half of what waits is named as needing the owner, and half of the tasks are on the work list too.
  const needs = items.filter((i) => i.state === "needs_you" && i.dir).map((i) => i.id);
  const listed = tasks.filter((_, n) => n % 2).map((t) => item(workId(t), { source: "task", state: t.done ? "done" : "not_started" }));
  const { waits, ...parts } = grouped([...items, ...listed], tasks, needs);
  const placed = [...waits.flatMap(([, list]) => list), ...Object.values(parts).flat()].map((i) => i.id);
  expect([...placed].sort()).toEqual([...items.map((i) => i.id), ...tasks.map(workId)].sort());
  expect(waits.flatMap(([, list]) => list.map((i) => i.id)).sort()).toEqual([...needs].sort());
  expect(waits[0][0]).toBe("People");
  expect(parts.others.every((i) => tasks.find((t) => workId(t) === i.id)?.owner !== "me")).toBe(true);
});

const tasks = [task("task-1", { title: "Book the flight", conversation_id: "c1" }), task("12", { title: "Send the file" }), task("21", { title: "Re-run the data", owner: "them" })];
const open = async (name: RegExp) => userEvent.click(await screen.findByRole("button", { name }));
const part = (name: string) => within(screen.getByRole("region", { name }));

test("a task is done with undo, given away and taken back, each at the press and told to the daemon", async () => {
  const work = tasks.slice(0, 2).map((t) => item(workId(t), { source: t.source === "you" ? "task" : "meeting", state: "not_started", title: t.title }));
  const { calls } = renderApp({ tasks, work }, { place: "tasks" });
  await open(/^Send the file/);
  await userEvent.click(screen.getByRole("button", { name: "Not mine" }));
  expect(await part("Others owe you").findByText("Send the file")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Mine" }));
  expect(await part("Yours").findByText("Send the file")).toBeTruthy();
  await waitFor(() => expect(calls.filter((c) => c.method === "PATCH").map((c) => [c.path, c.body])).toEqual([["/tasks/12", { owner: "them" }], ["/tasks/12", { owner: "me" }]]));
  await open(/^Book the flight/);
  // One row is open at a time.
  expect(screen.getAllByRole("button", { name: "Done" }).length).toBe(1);
  await userEvent.click(screen.getByRole("button", { name: "Done" }));
  await waitFor(() => expect(part("Yours").queryByText("Book the flight")).toBeNull());
  await userEvent.click(await screen.findByRole("button", { name: "Undo" }));
  await waitFor(() => expect(part("Yours").getByText("Book the flight")).toBeTruthy());
  expect(calls.filter((c) => c.path === "/work/task%3A1/mark").map((c) => c.body)).toEqual([{ mark: "done" }, { mark: "" }]);
});

test("a task given to June is asked in the task's own chat with where it came from", async () => {
  const { calls } = renderApp({ tasks }, { place: "tasks" });
  await open(/^Book the flight/);
  await userEvent.click(screen.getByRole("button", { name: "Let June do it" }));
  await waitFor(() => expect(calls.find((c) => c.path === "/ask")?.body).toMatchObject({ question: "Do this for me: Book the flight", conversation_id: "c1", context: 'This is about one thing on the user\'s list: "Book the flight". The user set it themselves.' }));
  expect(await screen.findByText("June is on it")).toBeTruthy();
});

test("Up, Down and Enter go through the rows and open them", async () => {
  renderApp({ tasks, work: [] }, { place: "work" });
  await open(/^Everything ›$/);
  await screen.findByText("Send the file");
  await userEvent.keyboard("{ArrowDown}{ArrowDown}{Enter}");
  const rows = screen.getAllByRole("button", { expanded: true }).filter((b) => b.hasAttribute("data-row"));
  expect(rows.map((b) => b.textContent)).toEqual([expect.stringContaining("Send the file")]);
  await userEvent.keyboard("{ArrowUp}");
  expect(document.activeElement?.textContent).toContain("Book the flight");
});

test("Bring back shows an item where it is to stand at the press, and the daemon's refusal puts it away again", async () => {
  const aside = item("session:a", { state: "set_aside", title: "Parser", question: "Merge?" });
  renderApp({ work: [aside], fails: ["POST /work/session%3Aa/mark"] }, { place: "tasks" });
  await open(/^Set aside/);
  await open(/^Parser/);
  await userEvent.click(screen.getByRole("button", { name: "Bring back: Parser" }));
  expect(await screen.findByText("Could not change that item")).toBeTruthy();
  expect(await part("Set aside").findByRole("button", { name: /^Parser/ })).toBeTruthy();
});

test("a running job's row leaves at the press of Stop, and is there again when it is refused", async () => {
  const job = item("job:7", { source: "job", running: true, title: "Tidy the exports" });
  renderApp({ work: [job] }, { place: "tasks" });
  await open(/^Tidy the exports/);
  const daemon = globalThis.fetch;
  let refuse = () => {};
  vi.stubGlobal("fetch", (input: Request | string, init?: RequestInit) => {
    const url = typeof input === "string" ? input : input.url;
    return url.endsWith("/stop") ? new Promise<Response>((r) => (refuse = () => r(new Response("", { status: 500 })))) : daemon(input, init);
  });
  await userEvent.click(screen.getByRole("button", { name: "Stop: Tidy the exports" }));
  await waitFor(() => expect(screen.queryByText("Tidy the exports")).toBeNull());
  refuse();
  expect((await screen.findAllByText("Tidy the exports")).length).toBeGreaterThan(0);
});

test("what is typed under an opened task goes to that task's own chat with which task it is, and the page stays", async () => {
  const { calls, store } = renderApp({ tasks }, { place: "tasks" });
  await open(/^Send the file/);
  await userEvent.type(screen.getByPlaceholderText("Ask June about this task"), "who asked for it?{Enter}");
  await waitFor(() => expect(calls.find((c) => c.path === "/ask")?.body).toMatchObject({ question: "who asked for it?", conversation_id: "new", context: expect.stringContaining('"Send the file". June noticed it in Budget review.') }));
  expect(store.getState().ui).toMatchObject({ place: "work", workAll: true });
});
