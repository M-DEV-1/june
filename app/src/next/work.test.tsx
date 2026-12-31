// @vitest-environment jsdom
import { HOLD_MS } from "../actions";
import { act, cleanup, screen, waitFor, within, fireEvent } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";

import { OPEN_AT_KEY } from "../app/state";
import { DEAF_MS } from "../box";
import { closeNotice } from "../shared/notice";
import type { DaemonEvent } from "../shared/wire";
import { juneApi, type PagePart, type WorkItem, type WorkPage } from "./api";
import { makeStore, progress, ui, type AppStore } from "./store";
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

const press = async (name: string | RegExp) => userEvent.click(await screen.findByRole("button", { name }));
const gone = (left: () => void) => waitFor(left, { timeout: HOLD_MS + 2000 });
/** Answers the requests a test names itself, and leaves the rest to the fake daemon. */
const daemonBut = (own: (url: string, request: Request) => Response | undefined | Promise<Response | undefined>) => {
  const daemon = globalThis.fetch;
  vi.stubGlobal("fetch", async (request: Request) => (await own(request.url, request.clone() as Request)) ?? daemon(request));
};

/** Types words in the box under the card in front and, once its Send takes a press, presses it. */
const answer = async (words: string, to: string) => {
  await userEvent.type(await screen.findByPlaceholderText("Answer in words, or ask June anything"), `${words}{Enter}`);
  await screen.findByRole("button", { name: `Send to ${to}` });
  await new Promise((r) => setTimeout(r, DEAF_MS));
  await press(`Send to ${to}`);
};
/** Plays the daemon's event stream for the ask the fake daemon names: one event, or with none the end of June's run. */
const stream = (store: AppStore) => (ev?: Partial<DaemonEvent>) => act(() => void store.dispatch(ev ? progress.eventArrived({ id: "ask-1", type: "status", ...ev } as DaemonEvent) : progress.runEnded("ask-1")));
/** Everything the window posted that a session, a job or a person would get. */
const sent = (calls: { method: string; path: string }[]) => calls.filter((c) => c.method === "POST" && /\/(say|answer)$|^\/drafts\//.test(c.path));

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

test("a pressed answer waits three seconds with Undo and then goes with the question the owner saw", { timeout: 30000 }, async () => {
  const { calls } = renderApp({ work: [ask], page: page("One is stuck", part(ask, { replies: ["Use tabs"] })) }, { place: "work" });
  await press("Use tabs");
  expect(await screen.findByText("Sending to Export: Use tabs")).toBeTruthy();
  expect(calls.some((c) => c.path === "/jobs/j1/answer")).toBe(false);
  await gone(() => expect(calls).toContainEqual({ method: "POST", path: "/jobs/j1/answer", body: { text: "Use tabs", question: "Tabs?" } }));
  expect(await screen.findByText("Sent to Export: Use tabs")).toBeTruthy();
});

test("typed words go to June, whatever is shown, with the card in front or the open row of the list as what they may be about", async () => {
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
  // An open row of the list is the card.
  const row = await asked(async () => {
    await userEvent.click(await screen.findByRole("button", { name: ALL }));
    await press(/^Export Tabs\?/);
  });
  expect([row.path, row.body.item]).toEqual(["/ask", "job:j1"]);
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
  const field = screen.getByRole("textbox", { name: "Ask June" });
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
  expect(screen.getByText("June cannot reach this session.")).toBeTruthy();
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

test("what did not go is there after the page was loaded afresh, with its reason and its words, until it is put away", { timeout: 30000 }, async () => {
  const canned = { work: [session], page: page("", part(session)) };
  renderApp(canned, { place: "work" });
  daemonBut((url) => (url.endsWith("/say") ? new Response("The session has moved on.", { status: 409 }) : undefined));
  await answer("Yes", "tide");
  // A page that ends inside the wait says that nothing went.
  expect(makeStore().getState().ui.workUnsent.map((u) => [u.says, u.words])).toEqual([["Tide fix: The window closed first, so nothing was sent.", "Yes"]]);
  await screen.findByText("Tide fix: The session has moved on.", {}, { timeout: HOLD_MS + 2000 });
  cleanup();
  renderApp(canned, { place: "work" });
  expect(await screen.findByText("Tide fix: The session has moved on.")).toBeTruthy();
  await press("Back to the field");
  expect((screen.getByRole("textbox", { name: "Ask June" }) as HTMLTextAreaElement).value).toBe("Yes");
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

test("words typed under a card reach it only by a press on its Send, which Undo takes back with the words", { timeout: 30000 }, async () => {
  const { calls, store } = renderApp({ work: [session], page: page("", part(session)) }, { place: "work" });
  const emit = stream(store);
  const field = (await screen.findByPlaceholderText("Answer in words, or ask June anything")) as HTMLTextAreaElement;
  // A second Enter right after the first asks nothing more and sends nothing, and neither does a press on Send in its first moments.
  await userEvent.type(field, "Yes, merge it{Enter}{Enter}");
  await press("Send to tide");
  expect(screen.queryByText(/^Sending to/)).toBeNull();
  expect(calls.filter((c) => c.path === "/ask").map((c) => (c.body as { item: string }).item)).toEqual(["session:s1"]);
  // June's reading of the words is shown on the card, and still nothing goes.
  await waitFor(() => expect(store.getState().progress.run?.askId).toBe("ask-1"));
  emit({ type: "propose", text: "Yes, merge", detail: JSON.stringify({ do: "answer", item: "session:s1", question: "Merge it?" }) });
  expect(await screen.findByText("Yes, merge")).toBeTruthy();
  await new Promise((r) => setTimeout(r, HOLD_MS + 200));
  expect(sent(calls)).toEqual([]);
  await press("Send to tide");
  expect(await screen.findByText("Sending to Tide fix: Yes, merge")).toBeTruthy();
  await press("Undo");
  await waitFor(() => expect(field.value).toBe("Yes, merge"));
  await new Promise((r) => setTimeout(r, HOLD_MS + 200));
  expect(sent(calls)).toEqual([]);
  // Change it puts the words in the box, and a press on Send sends them with the question the owner saw.
  emit();
  await userEvent.type(field, "{Enter}");
  await press("Change it");
  expect(field.value).toBe("Yes, merge");
  emit();
  await answer("", "tide");
  await gone(() => expect(sent(calls)).toEqual([{ method: "POST", path: "/work/session%3As1/say", body: { text: "Yes, merge", question: "Merge it?" } }]));
});

test("what June proposes is dropped when the item asks something else, changes a reply without sending it, and puts off with Undo", async () => {
  const draft = item("draft:4", { state: "needs_you", source: "draft", title: "Tomas", draft: "Thursday works." });
  const { calls, store } = renderApp({ work: [session, draft], page: page("", part(session), part(draft)) }, { place: "work" });
  const emit = stream(store);
  const propose = (what: string, id: string, question: string, text = "") => emit({ type: "propose", text, detail: JSON.stringify({ do: what, item: id, question }) });
  const type = async (words: string) => userEvent.type(await screen.findByPlaceholderText("Answer in words, or ask June anything"), `${words}{Enter}`);
  const asked = () => waitFor(() => expect(store.getState().progress.run?.askId).toBe("ask-1"));
  await type("Yes");
  await asked();
  propose("answer", "session:s1", "Merge it?", "Yes, merge");
  expect(await screen.findByText("Yes, merge")).toBeTruthy();
  act(() => void store.dispatch(juneApi.util.updateQueryData("work", 7, (w) => void (w.items[0].question = "Delete it?"))));
  await waitFor(() => expect(screen.queryByRole("button", { name: "Send to tide" })).toBeNull());
  emit();
  // Not now, typed: the item is put off as its own button does it.
  await waitFor(() => expect(store.getState().progress.run).toBeUndefined());
  await type("later");
  await asked();
  propose("later", "session:s1", "Delete it?");
  expect(await screen.findByText("Not now: Tide fix")).toBeTruthy();
  expect(screen.getByRole("button", { name: "Undo" })).toBeTruthy();
  emit();
  // A reply is changed in its field, where the stored one can be put back.
  await waitFor(() => expect(store.getState().progress.run).toBeUndefined());
  const reply = (await screen.findByRole("textbox", { name: "Reply for Tomas" })) as HTMLTextAreaElement;
  await type("say Friday");
  await asked();
  propose("reword", "draft:4", "", "Friday works.");
  await waitFor(() => expect(reply.value).toBe("Friday works."));
  // A card that has just come in front is deaf to a press for a moment.
  await new Promise((r) => setTimeout(r, DEAF_MS));
  await press("Put the old one back");
  expect(reply.value).toBe("Thursday works.");
  expect(sent(calls)).toEqual([]);
});

test("words keep what they were begun under, whose name stands beside the box, whatever is opened afterwards", async () => {
  const { calls } = renderApp({ work: [session, ask], page: page("", part(session), part(ask)) }, { place: "work" });
  await userEvent.type(await screen.findByPlaceholderText("Answer in words, or ask June anything"), "Yes");
  expect(screen.getByText("About tide")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: ALL }));
  await press(/^Export Tabs\?/);
  expect(screen.getByText("About tide")).toBeTruthy();
  await userEvent.type(screen.getByRole("textbox", { name: "Ask June" }), "{Enter}");
  await waitFor(() => expect(calls.filter((c) => c.path === "/ask").map((c) => (c.body as { item?: string }).item)).toEqual(["session:s1"]));
  // With no words there is nothing to name.
  expect(screen.queryByText("About tide")).toBeNull();
});

test("Enter again in the empty box presses the Send June's proposal stands on, and nothing before it, in its first moments, on a held key or after the question changed", { timeout: 30000 }, async () => {
  const { calls, store } = renderApp({ work: [session], page: page("", part(session)) }, { place: "work" });
  const emit = stream(store);
  const propose = () => emit({ type: "propose", text: "Yes, merge", detail: JSON.stringify({ do: "answer", item: "session:s1", question: "Merge it?" }) });
  const field = await screen.findByPlaceholderText("Answer in words, or ask June anything");
  const sending = () => screen.queryByText(/^Sending to/);
  await userEvent.type(field, "Yes, merge it{Enter}");
  await waitFor(() => expect(store.getState().progress.run?.askId).toBe("ask-1"));
  await new Promise((r) => setTimeout(r, DEAF_MS));
  await userEvent.type(field, "{Enter}");
  expect(sending()).toBeNull();
  propose();
  await screen.findByText("Yes, merge");
  await userEvent.type(field, "{Enter}");
  expect(sending()).toBeNull();
  await new Promise((r) => setTimeout(r, DEAF_MS));
  fireEvent.keyDown(field, { key: "Enter", repeat: true });
  expect(sending()).toBeNull();
  // The item asks something else: the proposal is for nobody, and Enter sends nothing.
  act(() => void store.dispatch(juneApi.util.updateQueryData("work", 7, (w) => void (w.items[0].question = "Delete it?"))));
  await waitFor(() => expect(screen.queryByRole("button", { name: "Send to tide" })).toBeNull());
  await userEvent.type(field, "{Enter}");
  expect(sending()).toBeNull();
  act(() => void store.dispatch(juneApi.util.updateQueryData("work", 7, (w) => void (w.items[0].question = "Merge it?"))));
  await screen.findByRole("button", { name: "Send to tide" });
  await userEvent.type(field, "{Enter}");
  expect(await screen.findByText("Sending to Tide fix: Yes, merge")).toBeTruthy();
  expect(screen.getByRole("button", { name: "Undo" })).toBeTruthy();
  await gone(() => expect(sent(calls)).toEqual([{ method: "POST", path: "/work/session%3As1/say", body: { text: "Yes, merge", question: "Merge it?" } }]));
});

test("a second ask under the same card goes on in the first one's conversation, and one under another card begins anew", async () => {
  const { calls, store } = renderApp({ work: [session, ask], page: page("", part(session), part(ask)) }, { place: "work" });
  const emit = stream(store);
  const type = async (words: string) => {
    await userEvent.type(await screen.findByPlaceholderText("Answer in words, or ask June anything"), `${words}{Enter}`);
    await waitFor(() => expect(store.getState().progress.run?.askId).toBe("ask-1"));
    await emit({ type: "answer", text: `Answer to ${words}`, conversation_id: "new-ask" });
    await emit();
  };
  await type("What does it change?");
  await type("And the oldest one?");
  await press("Not now");
  await screen.findByText("About Export");
  await type("Why tabs?");
  expect(calls.filter((c) => c.path === "/ask").map((c) => c.body as { item: string; conversation_id: string }).map((b) => [b.item, b.conversation_id])).toEqual([
    ["session:s1", ""],
    ["session:s1", "new-ask"],
    ["job:j1", ""],
  ]);
});

test("a run of June that fails says so under the card with Try again and keeps the words and Send, and an ask that does not go puts the words back in the box only", async () => {
  const { calls, store } = renderApp({ work: [session], page: page("", part(session)) }, { place: "work" });
  const emit = stream(store);
  const field = (await screen.findByPlaceholderText("Answer in words, or ask June anything")) as HTMLTextAreaElement;
  await userEvent.type(field, "Yes, merge it{Enter}");
  await waitFor(() => expect(store.getState().progress.run?.askId).toBe("ask-1"));
  await emit({ type: "error", text: "The model did not answer." });
  await emit();
  expect(await screen.findByText("June could not answer that.")).toBeTruthy();
  expect(screen.getByText("Yes, merge it")).toBeTruthy();
  expect(screen.getByRole("button", { name: "Send to tide" })).toBeTruthy();
  await press("Try again");
  await waitFor(() => expect(calls.filter((c) => c.path === "/ask").map((c) => (c.body as { question: string }).question)).toEqual(["Yes, merge it", "Yes, merge it"]));
  expect(screen.queryByText("June could not answer that.")).toBeNull();
  await emit();
  // The daemon refuses the ask itself: the words are in the box again and nowhere else.
  await press("Change it");
  daemonBut((url, request) => (request.method === "POST" && url.endsWith("/ask") ? new Response("no", { status: 500 }) : undefined));
  await userEvent.type(field, "{Enter}");
  await waitFor(() => expect(field.value).toBe("Yes, merge it"));
  expect(screen.queryByRole("button", { name: "Send to tide" })).toBeNull();
  expect(sent(calls)).toEqual([]);
});

test("a reply June rewords keeps the one that stood there, the owner's own edit included, and Put the old one back restores exactly that", async () => {
  const draft = item("draft:4", { state: "needs_you", source: "draft", title: "Tomas", draft: "Thursday works." });
  const { calls, store } = renderApp({ work: [draft], page: page("", part(draft)) }, { place: "work" });
  const reply = (await screen.findByLabelText("Reply for Tomas")) as HTMLTextAreaElement;
  await userEvent.type(reply, " At nine.");
  await userEvent.type(screen.getByPlaceholderText("Answer in words, or ask June anything"), "say Friday{Enter}");
  await waitFor(() => expect(store.getState().progress.run?.askId).toBe("ask-1"));
  await stream(store)({ type: "propose", text: "Friday works.", detail: JSON.stringify({ do: "reword", item: "draft:4", question: "" }) });
  await waitFor(() => expect(reply.value).toBe("Friday works."));
  await new Promise((r) => setTimeout(r, DEAF_MS));
  await press("Put the old one back");
  expect(reply.value).toBe("Thursday works. At nine.");
  await press("Put the old one back");
  expect(reply.value).toBe("Thursday works.");
  expect(screen.queryByRole("button", { name: "Put the old one back" })).toBeNull();
  expect(sent(calls)).toEqual([]);
});
