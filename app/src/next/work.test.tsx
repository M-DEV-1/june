// @vitest-environment jsdom
import { HOLD_MS } from "../actions";
import { act, cleanup, screen, waitFor, within, fireEvent } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";

import { OPEN_AT_KEY } from "../app/state";
import { DEAF_MS } from "../box";
import { closeNotice } from "../shared/notice";
import { juneApi, type PagePart, type WorkItem, type WorkPage } from "./api";
import { makeStore, ui, type AppStore } from "./store";
import { renderApp as render } from "./testing";
import { STATUS_MS } from "./work";

const stores: AppStore[] = [];
const renderApp: typeof render = (...args) => {
  const app = render(...args);
  stores.push(app.store);
  return app;
};

afterEach(() => {
  cleanup();
  // What a test left waiting to go would go in a later one, since the wait is the store's.
  for (const { getState, dispatch } of stores.splice(0)) getState().ui.workOut.forEach((o) => dispatch(ui.workTakenBack(o.item.id)));
  localStorage.clear();
  vi.unstubAllGlobals();
});

const at = new Date(Date.now() - 60_000).toISOString();
const item = (id: string, over: Partial<WorkItem> = {}): WorkItem => ({ id, state: "in_progress", source: "session", title: id, last_at: new Date(Date.now() - 3600_000).toISOString(), ...over });
const ask = item("job:j1", { state: "needs_you", source: "job", title: "Export", question: "Tabs?", asks: true, dir: "/code/harbour" });
const session = item("session:s1", { state: "needs_you", title: "Tide fix", question: "Merge it?", say: true, resume: "claude --resume s1", dir: "/code/tide" });
const part = (i: WorkItem, over: Partial<PagePart> = {}): PagePart => ({ text: `About ${i.title}`, item: i.id, tier: "now", why: ["blocks", "Stopped until you answer"], ...over });

const JUNE = "Ask June, or give it something to do";
const press = async (name: string | RegExp) => userEvent.click(await screen.findByRole("button", { name }));
const gone = (left: () => void) => waitFor(left, { timeout: HOLD_MS + 2000 });
/** Answers the requests a test names itself, and leaves the rest to the fake daemon. */
const daemonBut = (own: (url: string, request: Request) => Response | undefined | Promise<Response | undefined>) => {
  const daemon = globalThis.fetch;
  vi.stubGlobal("fetch", async (request: Request) => (await own(request.url, request.clone() as Request)) ?? daemon(request));
};

/** A page whose parts for now are what needs the owner, as the daemon names them. */
const page = (lead: string, ...parts: PagePart[]): WorkPage => ({ at, lead, parts, needs: parts.filter((p) => p.tier === "now").map((p) => p.item) });

/** What opens the list, which says how many more wait when any do. */
const ALL = /^(Everything|\d+ more waits?) ›$/;

test("the count is how many can be gone through, one at a time, and it goes down with each one dealt with or put off", async () => {
  const other = item("job:j2", { state: "needs_you", source: "job", title: "Parser", question: "Merge?", asks: true });
  const quiet = item("session:o", { state: "needs_you", question: "Go on?" });
  const { calls } = renderApp({ work: [ask, other, quiet], page: page("Two wait", part(ask, { replies: ["Use tabs"] }), part(other), part(quiet, { tier: "next" })) }, { place: "work" });
  expect(await screen.findByRole("heading", { name: "About Export" })).toBeTruthy();
  expect(screen.getByText(/^Two need you/)).toBeTruthy();
  expect(screen.getByText("About Export").closest("article")?.textContent).toContain("harbour");
  expect(screen.queryByText("About session:o")).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "Use tabs" }));
  expect(await screen.findByRole("heading", { name: "About Parser" })).toBeTruthy();
  expect(screen.getByText(/^One needs you/)).toBeTruthy();
  expect(screen.getByText("Sending to Export: Use tabs")).toBeTruthy();
  // A second click right after belonged to the one before.
  await userEvent.click(screen.getByRole("button", { name: "Not now" }));
  expect(screen.getByRole("heading", { name: "About Parser" })).toBeTruthy();
  await new Promise((done) => setTimeout(done, DEAF_MS));
  await userEvent.click(screen.getByRole("button", { name: "Not now" }));
  expect(await screen.findByText("Nothing needs you")).toBeTruthy();
  expect(screen.queryByRole("article")).toBeNull();
  expect(calls).toContainEqual({ method: "POST", path: "/work/job%3Aj2/mark", body: { mark: "hidden" } });
  await userEvent.click(screen.getByRole("button", { name: ALL }));
  expect(screen.getByText("Go on?")).toBeTruthy();
});

test("a session's question is opened in the terminal with one press, and is then off the list", async () => {
  const asked = item("session:s1", { state: "needs_you", title: "Parser", question: "Merge?", resume: "claude --resume s1", dir: "/code/tide" });
  const { calls } = renderApp({ work: [asked], page: page("", part(asked)) }, { place: "work" });
  await userEvent.click(await screen.findByRole("button", { name: "Open it" }));
  await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.path === "/work/session%3As1/open")).toBe(true));
  expect(await screen.findByText("Nothing needs you")).toBeTruthy();
});

test("a session that cannot be opened shows its last turns, asked for with the window's own key", async () => {
  vi.stubGlobal("__TAURI_INTERNALS__", { invoke: async (name: string) => (name === "ipc_token" ? "secret" : undefined) });
  renderApp({ work: [session], page: page("", part(session)) }, { place: "work" });
  daemonBut((url, request) => {
    if (url.endsWith("/open")) return new Response("", { status: 409 });
    if (url.endsWith("/recent")) return request.headers.get("X-June-Token") ? Response.json({ says: "It runs in /code/tide.", turns: "claude: Merge it?" }) : new Response("", { status: 401 });
  });
  await press("Open it");
  expect(await screen.findByText("claude: Merge it?")).toBeTruthy();
});

test("an answer, pressed or in words, waits three seconds with Undo and then goes with the question the owner saw", { timeout: 30000 }, async () => {
  const { calls } = renderApp({ work: [ask], page: page("One is stuck", part(ask, { replies: ["Use tabs"] })) }, { place: "work" });
  await press("Use tabs");
  expect(await screen.findByText("Sending to Export: Use tabs")).toBeTruthy();
  expect(calls.some((c) => c.path === "/jobs/j1/answer")).toBe(false);
  await gone(() => expect(calls).toContainEqual({ method: "POST", path: "/jobs/j1/answer", body: { text: "Use tabs", question: "Tabs?" } }));
  expect(await screen.findByText("Sent to Export: Use tabs")).toBeTruthy();
  cleanup();
  const typed = renderApp({ work: [ask], page: page("One is stuck", part(ask)) }, { place: "work" });
  await press("Answer in words");
  // The field says who gets the words and has the keyboard.
  const field = screen.getByRole("textbox", { name: "To Export" }) as HTMLTextAreaElement;
  expect(screen.getByText("To Export")).toBeTruthy();
  expect(document.activeElement).toBe(field);
  await userEvent.keyboard("Tabs, please{Enter}");
  expect(await screen.findByText("Sending to Export: Tabs, please")).toBeTruthy();
  expect(screen.queryByText("To Export")).toBeNull();
  // Undo puts the item in front and the words in the field, for whom they were.
  await press("Undo");
  expect(await screen.findByRole("heading", { name: "About Export" })).toBeTruthy();
  await waitFor(() => expect(field.value).toBe("Tabs, please"));
  expect(screen.getByText("To Export")).toBeTruthy();
  await new Promise((r) => setTimeout(r, HOLD_MS + 200));
  expect(typed.calls.some((c) => c.path === "/jobs/j1/answer")).toBe(false);
  await userEvent.type(field, "{Enter}");
  await gone(() => expect(typed.calls).toContainEqual({ method: "POST", path: "/jobs/j1/answer", body: { text: "Tabs, please", question: "Tabs?" } }));
  expect(typed.calls.some((c) => c.path === "/ask")).toBe(false);
});

test("typed words go to June, whatever is shown, and to an item only after Answer in words on it", async () => {
  const told = (calls: { method: string; path: string; body?: unknown }[]) => calls.filter((c) => c.method === "POST" && (c.path === "/ask" || /(answer|say)$/.test(c.path)));
  const asked = async (before: () => Promise<unknown>) => {
    const { calls } = renderApp({ work: [session, ask], page: page("", part(session), part(ask)) }, { place: "work" });
    await screen.findByRole("heading", { name: "About Tide fix" });
    await before();
    await userEvent.type(screen.getByRole("textbox", { name: "Ask June" }), "When does the oven arrive{Enter}");
    await waitFor(() => expect(told(calls).length).toBe(1));
    cleanup();
    return told(calls)[0] as { path: string; body: { item?: string } };
  };
  // A card in front goes along as what the words may be about.
  const front = await asked(async () => {});
  expect([front.path, front.body.item]).toEqual(["/ask", "session:s1"]);
  // With everything open no card is on the screen, so none goes along.
  const all = await asked(async () => userEvent.click(await screen.findByRole("button", { name: ALL })));
  expect([all.path, all.body.item]).toEqual(["/ask", undefined]);
  const left = await asked(async () => {
    await press("Answer in words");
    await userEvent.keyboard("half{Escape}");
    expect(screen.getByText("To Tide fix")).toBeTruthy();
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByText("To Tide fix")).toBeNull();
  });
  expect(left.path).toBe("/ask");
});

test("a step that lacks something takes the words typed on the page as what was missing, and opens no chat", async () => {
  const task = item("task:3", { state: "not_started", source: "task", title: "Reply to Tomas" });
  const lacking = part(task, { tier: "later", ready: { label: "Draft the reply", text: "", note: "I need the date of the walk-through.", at } });
  const app = renderApp({ work: [task], page: page("A quiet day", lacking) }, { place: "work" });
  const { calls, store } = app;
  await press("Answer in words");
  const field = screen.getByPlaceholderText("Tell June what is missing");
  await userEvent.type(field, "Thursday at ten");
  // The page changes under the words: the step is offered afresh. They still go where they were begun.
  act(() => void store.dispatch(juneApi.util.updateQueryData("work", 7, (w) => void (w.page.parts[0].ready = null))));
  await userEvent.type(field, "{Enter}");
  await waitFor(() => expect(calls).toContainEqual({ method: "POST", path: "/work/task%3A3/step", body: { label: "Draft the reply", told: "Thursday at ten" } }));
  expect(calls.some((c) => c.path === "/ask")).toBe(false);
  cleanup();
  // The same when the item is the one in front.
  const waits = { ...task, state: "needs_you" as const };
  const front = renderApp({ work: [waits], page: page("", { ...lacking, ready: { label: "Draft the reply", text: "", note: "I need the date.", at } }) }, { place: "work" });
  await press("Answer in words");
  await userEvent.type(screen.getByPlaceholderText("Tell June what is missing"), "Friday{Enter}");
  await waitFor(() => expect(front.calls).toContainEqual({ method: "POST", path: "/work/task%3A3/step", body: { label: "Draft the reply", told: "Friday" } }));
  expect(front.calls.some((c) => c.path === "/ask")).toBe(false);
});

test("the page at rest names June's own running jobs, the newest by name and the rest as a count, and a press opens everything", async () => {
  const job = (n: number, title: string, last_at: string) => item(`job:r${n}`, { source: "job", running: true, title, last_at });
  const jobs = [job(1, "Restore the backup", "2026-01-02T09:00:00Z"), job(2, "Write the picker tests", "2026-01-02T11:00:00Z"), job(3, "Tidy the exports", "2026-01-02T10:00:00Z")];
  const session = item("session:mine", { running: true, title: "My own session" });
  renderApp({ work: [...jobs, session], page: page("A quiet day") }, { place: "work" });
  await userEvent.click(await screen.findByRole("button", { name: /Write the picker tests and 2 more/ }));
  expect(await screen.findByRole("region", { name: "Everything" })).toBeTruthy();
  cleanup();
  renderApp({ work: [session], page: page("A quiet day") }, { place: "work" });
  await screen.findByText("A quiet day");
  expect(screen.queryByText(/My own session/)).toBeNull();
});

test("more that waits is listed by one button under the card and stepped through by Left and Right, but not while words are in the field", async () => {
  const more = [2, 3].map((n) => item(`job:j${n}`, { state: "needs_you", source: "job", title: `Job ${n}`, question: "Go on?", asks: true }));
  renderApp({ work: [ask, ...more], page: page("", part(ask), ...more.map((m) => part(m))) }, { place: "work" });
  const front = (name: string) => screen.findByRole("heading", { name });
  await front("About Export");
  await userEvent.click(screen.getByRole("button", { name: "2 more wait ›" }));
  expect(within(screen.getByRole("region", { name: "Waits for you" })).getAllByRole("button").length).toBe(3);
  await press("One at a time");
  await userEvent.keyboard("{ArrowRight}");
  await front("About Job 2");
  await userEvent.keyboard("{ArrowRight}");
  await front("About Job 3");
  await userEvent.keyboard("{ArrowLeft}{ArrowLeft}");
  await front("About Export");
  // The hidden status names the one in front for a screen reader.
  expect(screen.getByText("Three need you. About Export")).toBeTruthy();
  // While the draft holds words the keys do not step, wherever the focus is.
  await userEvent.keyboard("{ArrowRight}");
  await front("About Job 2");
  const field = screen.getByPlaceholderText(JUNE);
  await userEvent.type(field, "Tabs");
  (field as HTMLElement).blur();
  await userEvent.keyboard("{ArrowRight}{ArrowLeft}{ArrowLeft}");
  expect(screen.getByRole("heading", { name: "About Job 2" })).toBeTruthy();
});

test("a finished review is approved or its note copied, and a session that takes an answer is answered, each with one press", { timeout: 30000 }, async () => {
  const verdict = (v: string) => ({ verdict: v, why: "the retry can run twice", must_fix: [{ breaks: "Two workers can take one job", where: "queue.go", fix: "Lock the row" }], note: "Please lock the row first." });
  const ready = item("review:1", { state: "needs_you", source: "review", title: "Retry change", pr: "https://example.test/pull/7", review: { id: 1, number: 7, url: "https://example.test/pull/7", author: "ines", verdict: verdict("ready") } });
  const first = renderApp({ work: [ready], page: page("", part(ready)) }, { place: "work" });
  expect(await screen.findByText("Ready to approve: the retry can run twice")).toBeTruthy();
  expect(screen.getByText("ines")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Approve #7" }));
  // It waits, out of the way, and can be taken back: then the review is in front again and nothing was sent.
  expect(await screen.findByText("Approving #7")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Approve #7" })).toBeNull();
  // Undo counts from the moment it is pressed down.
  fireEvent.pointerDown(screen.getByRole("button", { name: "Undo" }), { button: 0 });
  expect(await screen.findByRole("button", { name: "Approve #7" })).toBeTruthy();
  await new Promise((r) => setTimeout(r, HOLD_MS + 200));
  expect(first.calls.some((c) => c.path === "/reviews/1/approve")).toBe(false);
  // Left alone it goes once the wait is over, and says so.
  await userEvent.click(screen.getByRole("button", { name: "Approve #7" }));
  expect(first.calls.some((c) => c.path === "/reviews/1/approve")).toBe(false);
  await waitFor(() => expect(first.calls.filter((c) => c.method === "POST" && c.path === "/reviews/1/approve").length).toBe(1), { timeout: HOLD_MS + 2000 });
  expect(await screen.findByText("Approved #7")).toBeTruthy();
  cleanup();
  // Once it is on its way there is no Undo, however long the answer takes.
  renderApp({ work: [ready], page: page("", part(ready)) }, { place: "work" });
  const quick = globalThis.fetch;
  let went = false;
  vi.stubGlobal("fetch", async (input: Request | string, init?: RequestInit) => ((typeof input === "string" ? input : input.url).endsWith("/approve") ? ((went = true), new Promise(() => {})) : quick(input, init)));
  await userEvent.click(await screen.findByRole("button", { name: "Approve #7" }));
  expect(await screen.findByRole("button", { name: "Undo" })).toBeTruthy();
  await waitFor(() => expect(went).toBe(true), { timeout: HOLD_MS + 2000 });
  await waitFor(() => expect(screen.queryByRole("button", { name: "Undo" })).toBeNull());
  expect(screen.queryByRole("button", { name: "Approve #7" })).toBeNull();
  vi.unstubAllGlobals();
  cleanup();
  // An approval the daemon refuses, and one taken back, stand in front again however many others wait, and the refusal names the pull request.
  const others = [ask, item("job:j2", { state: "needs_you", source: "job", title: "Parser", question: "Merge?", asks: true })];
  renderApp({ work: [...others, ready], page: page("", ...others.map((o) => part(o)), part(ready)) }, { place: "work" });
  daemonBut((url) => (url.endsWith("/approve") ? new Response("The pull request has new commits since the review.", { status: 409 }) : undefined));
  await screen.findByRole("heading", { name: "About Export" });
  await userEvent.keyboard("{ArrowRight}");
  await screen.findByRole("heading", { name: "About Retry change" });
  await new Promise((done) => setTimeout(done, DEAF_MS));
  await press("Approve #7");
  expect(await screen.findByRole("heading", { name: "About Export" })).toBeTruthy();
  await press("Undo");
  expect(await screen.findByRole("heading", { name: "About Retry change" })).toBeTruthy();
  await new Promise((done) => setTimeout(done, DEAF_MS));
  await press("Approve #7");
  expect(await screen.findByText("#7 Retry change: The pull request has new commits since the review.", {}, { timeout: HOLD_MS + 2000 })).toBeTruthy();
  expect(screen.getByRole("heading", { name: "About Retry change" })).toBeTruthy();
  vi.unstubAllGlobals();
  cleanup();
  const copied: string[] = [];
  vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText: async (t: string) => void copied.push(t) } });
  const not = { ...ready, review: { ...ready.review!, verdict: verdict("not_ready") } };
  renderApp({ work: [not], page: page("", part(not)) }, { place: "work" });
  await userEvent.type(await screen.findByRole("textbox", { name: "The note" }), " Thanks.");
  await userEvent.click(screen.getByRole("button", { name: "Copy note" }));
  expect(await screen.findByRole("button", { name: "Copied" })).toBeTruthy();
  expect(copied).toEqual(["Please lock the row first. Thanks."]);
  expect(screen.queryByRole("button", { name: /Approve/ })).toBeNull();
  cleanup();
  const asks = item("session:s1", { state: "needs_you", title: "Tide fix", question: "Merge it?", resume: "claude --resume s1", dir: "/code/tide", say: true });
  const third = renderApp({ work: [asks], page: page("", part(asks, { replies: ["Yes, merge"] })) }, { place: "work" });
  await userEvent.click(await screen.findByRole("button", { name: "Yes, merge" }));
  await gone(() => expect(third.calls).toContainEqual({ method: "POST", path: "/work/session%3As1/say", body: { text: "Yes, merge", question: "Merge it?" } }));
  expect(await screen.findByText("Sent to Tide fix: Yes, merge")).toBeTruthy();
  cleanup();
  // What it was refused is allowed by a press that carries only the question shown.
  const refused = { ...asks, question: "It wants to run this, and needs your yes:\nrm -r labels", allow: true };
  const fourth = renderApp({ work: [refused], page: page("", part(refused)) }, { place: "work" });
  await userEvent.click(await screen.findByRole("button", { name: "Allow" }));
  expect(await screen.findByText("Allowing it for Tide fix")).toBeTruthy();
  await gone(() => expect(fourth.calls).toContainEqual({ method: "POST", path: "/work/session%3As1/allow", body: { question: refused.question } }));
  expect(await screen.findByText("Allowed for Tide fix")).toBeTruthy();
  expect(fourth.calls.some((c) => c.path.endsWith("/say"))).toBe(false);
  cleanup();
  // The same session once it no longer takes an answer: only the way to open it, and the field is June's again.
  renderApp({ work: [{ ...asks, say: false }], page: page("", part(asks, { replies: ["Yes, merge"] })) }, { place: "work" });
  expect(await screen.findByRole("button", { name: "Open it" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Yes, merge" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Answer in words" })).toBeNull();
  expect(screen.getByText("June cannot reach this session.")).toBeTruthy();
});

test("words for an item go with the question they were begun under, and to nothing once it asks something else or is gone", { timeout: 30000 }, async () => {
  const { calls, store } = renderApp({ work: [session, ask], page: page("", part(session), part(ask)) }, { place: "work" });
  const change = (to: (items: WorkItem[]) => void) => act(() => void store.dispatch(juneApi.util.updateQueryData("work", 7, (w) => to(w.items))));
  // From a row of the list, with nothing of it in front.
  await userEvent.click(await screen.findByRole("button", { name: ALL }));
  await press(/^Tide fix Merge it\?/);
  await press("Answer in words");
  await userEvent.keyboard("Yes");
  const field = screen.getByRole("textbox", { name: "To Tide fix" }) as HTMLTextAreaElement;
  const box = () => field.value;
  change((items) => void (items[0].question = "Delete it?"));
  expect(await screen.findAllByText("Delete it?")).toBeTruthy();
  await userEvent.type(field, "{Enter}");
  expect(await screen.findByText("Tide fix is not waiting for this any more, so nothing was sent.")).toBeTruthy();
  // The words go back into the field only by a press, and pressed again on the item they are for what is asked now.
  expect(box()).toBe("");
  await press("Back to the field");
  expect(box()).toBe("Yes");
  await press("Answer in words");
  change((items) => void items.splice(0, 1));
  await waitFor(() => expect(screen.queryByText("Delete it?")).toBeNull());
  await userEvent.type(field, "{Enter}");
  await press("Back to the field");
  expect(box()).toBe("Yes");
  expect(screen.getByText("To Tide fix")).toBeTruthy();
  expect(calls.some((c) => c.method === "POST")).toBe(false);
  // With no words begun the field is June's again by itself.
  await userEvent.clear(field);
  await waitFor(() => expect(screen.queryByText("To Tide fix")).toBeNull());
});

test("an answer that did not go comes back with its reason and its words, but never into other words, unless it may have arrived", { timeout: 30000 }, async () => {
  let status = 409;
  const sent: unknown[] = [];
  renderApp({ work: [session], page: page("", part(session)) }, { place: "work" });
  daemonBut(async (url, request) => (url.endsWith("/say") ? (sent.push(await request.json()), new Response("June did not send that.", { status })) : undefined));
  await press("Answer in words");
  const field = document.activeElement as HTMLTextAreaElement;
  await userEvent.keyboard("Yes{Enter}");
  await userEvent.type(field, "one more thing");
  expect(await screen.findByText("Tide fix: June did not send that.", {}, { timeout: HOLD_MS + 2000 })).toBeTruthy();
  expect(field.value).toBe("one more thing");
  expect(screen.queryByText("To Tide fix")).toBeNull();
  // An empty field stays empty until the owner asks for the words, and what is begun there is still June's afterwards.
  await userEvent.clear(field);
  expect([field.value, screen.queryByText("To Tide fix")]).toEqual(["", null]);
  await userEvent.type(field, "for June");
  await press("Back to the field");
  expect(field.value).toBe("Yes");
  expect(screen.getByText("To Tide fix")).toBeTruthy();
  expect(screen.queryByText("Tide fix: June did not send that.")).toBeNull();
  status = 500;
  await userEvent.type(field, "{Enter}");
  expect(await screen.findByText("Tide fix: Look at the session before you send it again.", {}, { timeout: HOLD_MS + 2000 })).toBeTruthy();
  expect(field.value).toBe("for June");
  expect(screen.queryByRole("button", { name: "Back to the field" })).toBeNull();
  await press("Put away");
  expect(screen.queryByText(/Look at the session/)).toBeNull();
  expect(sent).toEqual([{ text: "Yes", question: "Merge it?" }, { text: "Yes", question: "Merge it?" }]);
});

test("each of several things that wait can be taken back, also beside a notice and after the page was left", async () => {
  const other = item("job:j2", { state: "needs_you", source: "job", title: "Parser", question: "Merge?", asks: true });
  const { store, calls } = renderApp({ work: [ask, other], page: page("", part(ask, { replies: ["Use tabs"] }), part(other, { replies: ["Merge"] })) }, { place: "work" });
  await press("Use tabs");
  await new Promise((done) => setTimeout(done, DEAF_MS));
  await press("Merge");
  act(() => void store.dispatch(ui.noticed({ text: "Opened in your terminal", kind: "info" })));
  act(() => void store.dispatch(ui.placeShown("days")));
  await waitFor(() => expect(screen.queryByText("Sending to Export: Use tabs")).toBeNull());
  act(() => void store.dispatch(ui.placeShown("work")));
  act(() => void store.dispatch(ui.noticed({ text: "Opened in your terminal", kind: "info" })));
  const undo = async (words: string) => userEvent.click(within((await screen.findByText(words)).parentElement!).getByRole("button", { name: "Undo" }));
  await undo("Sending to Export: Use tabs");
  expect(await screen.findByRole("heading", { name: "About Export" })).toBeTruthy();
  await undo("Sending to Parser: Merge");
  await new Promise((r) => setTimeout(r, HOLD_MS + 200));
  expect(calls.some((c) => c.path.endsWith("/answer"))).toBe(false);
});

test("words begun for somebody are not in a new chat, and are there again when that somebody has the field", async () => {
  const { store, calls } = renderApp({ work: [ask], page: page("", part(ask)) }, { place: "work" });
  await press("Answer in words");
  await userEvent.keyboard("Tell Ines yes");
  act(() => void store.dispatch(ui.chatDraftOpened()));
  await waitFor(() => expect(screen.queryByText("To Export")).toBeNull());
  const chat = (await screen.findByRole("textbox", { name: "Ask June" })) as HTMLTextAreaElement;
  expect(chat.value).toBe("");
  await userEvent.type(chat, "{Enter}");
  expect(calls.some((c) => c.path === "/ask")).toBe(false);
  act(() => void store.dispatch(ui.placeShown("work")));
  expect(((await screen.findByRole("textbox", { name: "To Export" })) as HTMLTextAreaElement).value).toBe("Tell Ines yes");
});

test("what did not go is there after the page was loaded afresh, with its reason and its words, until it is put away", { timeout: 30000 }, async () => {
  const canned = { work: [session], page: page("", part(session)) };
  renderApp(canned, { place: "work" });
  daemonBut((url) => (url.endsWith("/say") ? new Response("The session has moved on.", { status: 409 }) : undefined));
  await press("Answer in words");
  await userEvent.keyboard("Yes{Enter}");
  // A page that ends inside the wait says that nothing went.
  expect(makeStore().getState().ui.workUnsent.map((u) => [u.says, u.words])).toEqual([["Tide fix: The window closed first, so nothing was sent.", "Yes"]]);
  await screen.findByText("Tide fix: The session has moved on.", {}, { timeout: HOLD_MS + 2000 });
  cleanup();
  renderApp(canned, { place: "work" });
  expect(await screen.findByText("Tide fix: The session has moved on.")).toBeTruthy();
  await press("Back to the field");
  expect((screen.getByRole("textbox", { name: "To Tide fix" }) as HTMLTextAreaElement).value).toBe("Yes");
  expect(makeStore().getState().ui.workUnsent).toEqual([]);
});

test("a refused answer says nothing was sent, beside the question the job asks now", { timeout: 30000 }, async () => {
  renderApp({ work: [ask], page: page("One is stuck", part(ask, { replies: ["Use tabs"] })) }, { place: "work" });
  const daemon = globalThis.fetch;
  vi.stubGlobal("fetch", async (input: Request | string, init?: RequestInit) => {
    const url = typeof input === "string" ? input : input.url;
    if (url.endsWith("/answer")) return new Response("it asks something else", { status: 409 });
    if (!url.includes("/work?")) return daemon(input, init);
    return Response.json({ items: [{ ...ask, question: "Spaces?" }], page: page("", part(ask, { text: "It asks about spaces", replies: ["Use tabs"] })) });
  });
  await userEvent.click(await screen.findByRole("button", { name: "Use tabs" }));
  expect(await screen.findByText("It asks about spaces", {}, { timeout: HOLD_MS + 2000 })).toBeTruthy();
  expect(await screen.findByText("Export: It is not asking that any more, so nothing was sent.")).toBeTruthy();
});

test("a press moves a question out of the way before the daemon answers, and a refusal brings it back", async () => {
  const other = item("job:j2", { state: "needs_you", source: "job", title: "Parser", question: "Merge?", asks: true });
  renderApp({ work: [ask, other], page: page("Two wait", part(ask), part(other)) }, { place: "work" });
  const press = await screen.findByRole("button", { name: "Not now" });
  const daemon = globalThis.fetch;
  let refuse = () => {};
  vi.stubGlobal("fetch", (r: Request) => (r.url.endsWith("/mark") ? new Promise<Response>((done) => (refuse = () => done(new Response("no", { status: 500 })))) : daemon(r)));
  await userEvent.click(press);
  // The pointer is on a button of the next question when the refusal comes.
  expect(await screen.findByRole("heading", { name: "About Parser" })).toBeTruthy();
  await userEvent.hover(screen.getByRole("button", { name: "Not now" }));
  refuse();
  expect(await screen.findByRole("heading", { name: "About Export" })).toBeTruthy();
  expect(await screen.findByText("Could not change that item")).toBeTruthy();
});

test("putting a question off can be undone", async () => {
  const { calls } = renderApp({ work: [ask] }, { place: "work" });
  await userEvent.click(await screen.findByRole("button", { name: "Not now" }));
  await userEvent.click(await screen.findByRole("button", { name: "Undo" }));
  await waitFor(() => expect(calls.filter((c) => c.path === "/work/job%3Aj1/mark").map((c) => c.body)).toEqual([{ mark: "hidden" }, { mark: "" }]));
  expect(await screen.findByRole("button", { name: "Not now" })).toBeTruthy();
});

test("a changed reply is stored before it is sent", { timeout: 30000 }, async () => {
  const reply = item("draft:7", { state: "needs_you", source: "draft", title: "Ines: review", question: "Before Friday", draft: "Looks good" });
  const { calls } = renderApp({ work: [reply] }, { place: "work" });
  await userEvent.type(await screen.findByRole("textbox", { name: "Reply for Ines: review" }), "!");
  await userEvent.click(within(screen.getByRole("article")).getByRole("button", { name: "Send" }));
  // The reply waits like an approval, and goes when the wait is over.
  expect(await screen.findByText("Sending: Looks good!")).toBeTruthy();
  expect(calls.some((c) => c.path === "/drafts/7/send")).toBe(false);
  await screen.findByText("Sent: Looks good!", {}, { timeout: HOLD_MS + 2000 });
  expect(calls.filter((c) => c.path.startsWith("/drafts/"))).toEqual([
    { method: "POST", path: "/drafts/7/reply", body: { reply: "Looks good!" } },
    { method: "POST", path: "/drafts/7/send", body: { reply: "Looks good!" } },
  ]);
});

test("putting off a prepared reply only sets it aside, and can be undone", async () => {
  const reply = item("draft:7", { state: "needs_you", source: "draft", title: "Ines: review", question: "Before Friday", draft: "Looks good" });
  const { calls } = renderApp({ work: [reply] }, { place: "work" });
  await userEvent.click(await screen.findByRole("button", { name: "Not now" }));
  await userEvent.click(await screen.findByRole("button", { name: "Undo" }));
  expect(await screen.findByRole("textbox", { name: "Reply for Ines: review" })).toBeTruthy();
  expect(calls.filter((c) => c.method === "POST")).toEqual([{ mark: "hidden" }, { mark: "" }].map((body) => ({ method: "POST", path: "/work/draft%3A7/mark", body })));
});

test("an item opened from the bar is the card, whether the window was open or not", async () => {
  const other = item("job:o", { state: "needs_you", source: "job", title: "Parser", question: "Merge?", asks: true });
  const two = page("Two wait", part(ask), part(other));
  const target = (id: string) => localStorage.setItem(OPEN_AT_KEY, JSON.stringify({ place: "work", id }));
  target(other.id);
  renderApp({ work: [ask, other], page: two }, { place: "chats" });
  expect(await screen.findByRole("heading", { name: "About Parser" })).toBeTruthy();
  target(ask.id);
  window.dispatchEvent(new StorageEvent("storage", { key: OPEN_AT_KEY, newValue: "x" }));
  expect(await screen.findByRole("heading", { name: "About Export" })).toBeTruthy();
});

test("a notice closed in the bar goes from the app", async () => {
  const { store } = renderApp({ work: [ask] }, { place: "work" });
  await screen.findByRole("button", { name: "Not now" });
  act(() => void store.dispatch(ui.liveNoticeSet({ kind: "brief", id: "", title: "Brief", body: "" })));
  expect(screen.getAllByRole("group", { name: "Notice from June" }).length).toBeGreaterThan(0);
  closeNotice({ kind: "brief", id: "", title: "Brief" });
  const key = "june-notice-closed";
  act(() => void window.dispatchEvent(new StorageEvent("storage", { key, newValue: localStorage.getItem(key) })));
  expect(screen.queryByRole("group", { name: "Notice from June" })).toBeNull();
});

test("a page with nothing waiting on it shows what is new at once, even with words in the field", async () => {
  const { store } = renderApp({ work: [] }, { place: "work" });
  await userEvent.type(await screen.findByPlaceholderText("Ask June, or give it something to do"), "one more thing");
  const daemon = globalThis.fetch;
  vi.stubGlobal("fetch", async (input: Request | string, init?: RequestInit) => {
    const url = typeof input === "string" ? input : input.url;
    if (!url.includes("/work?")) return daemon(input, init);
    return Response.json({ items: [ask], page: page("One is stuck", part(ask, { text: "The export waits on tabs or spaces" })) });
  });
  act(() => void store.dispatch(juneApi.util.invalidateTags(["Work"])));
  expect(await screen.findByText("The export waits on tabs or spaces")).toBeTruthy();
});

test("the page says one thing that happened at a time, and it goes after a few seconds", async () => {
  const { store } = renderApp({ work: [ask], page: page("One is stuck", part(ask, { replies: ["Use tabs"] })) }, { place: "work" });
  await screen.findByRole("button", { name: "Use tabs" });
  act(() => void store.dispatch(ui.noticed({ text: "The job is not asking that any more, so nothing was sent", kind: "error" })));
  expect(await screen.findByText(/nothing was sent/)).toBeTruthy();
  // What is done next takes the refusal's place.
  await userEvent.click(screen.getByRole("button", { name: "Not now" }));
  expect(await screen.findByText("Not now: Export")).toBeTruthy();
  expect(screen.queryByText(/nothing was sent/)).toBeNull();
  // A word from elsewhere takes its place in turn, and then goes by itself.
  vi.useFakeTimers({ shouldAdvanceTime: true });
  act(() => void store.dispatch(ui.noticed({ text: "Opened in your terminal", kind: "info" })));
  expect(screen.queryByText("Not now: Export")).toBeNull();
  expect(screen.getByText("Opened in your terminal")).toBeTruthy();
  act(() => void vi.advanceTimersByTime(STATUS_MS));
  expect(screen.queryByText("Opened in your terminal")).toBeNull();
  expect(screen.queryByText("Not now: Export")).toBeNull();
  vi.useRealTimers();
});
