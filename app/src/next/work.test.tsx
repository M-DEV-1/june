// @vitest-environment jsdom
import { HOLD_MS } from "../actions";
import { act, cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";

import { OPEN_AT_KEY } from "../app/state";
import { DEAF_MS } from "../box";
import { closeNotice } from "../shared/notice";
import { juneApi, type PagePart, type WorkItem, type WorkPage } from "./api";
import { ui } from "./store";
import { renderApp } from "./testing";
import { STATUS_MS } from "./work";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const at = new Date(Date.now() - 60_000).toISOString();
const item = (id: string, over: Partial<WorkItem> = {}): WorkItem => ({ id, state: "in_progress", source: "session", title: id, last_at: new Date(Date.now() - 3600_000).toISOString(), ...over });
const ask = item("job:j1", { state: "needs_you", source: "job", title: "Export", question: "Tabs?", asks: true, dir: "/code/harbour" });
const part = (i: WorkItem, over: Partial<PagePart> = {}): PagePart => ({ text: `About ${i.title}`, item: i.id, tier: "now", why: ["blocks", "Stopped until you answer"], ...over });

/** A page whose parts for now are what needs the owner, as the daemon names them. */
const page = (lead: string, ...parts: PagePart[]): WorkPage => ({ at, lead, parts, needs: parts.filter((p) => p.tier === "now").map((p) => p.item) });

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
  expect(screen.getByText("Sent to Export: Use tabs")).toBeTruthy();
  // A second click right after belonged to the one before.
  await userEvent.click(screen.getByRole("button", { name: "Not now" }));
  expect(screen.getByRole("heading", { name: "About Parser" })).toBeTruthy();
  await new Promise((done) => setTimeout(done, DEAF_MS));
  await userEvent.click(screen.getByRole("button", { name: "Not now" }));
  expect(await screen.findByText("Nothing needs you")).toBeTruthy();
  expect(screen.queryByRole("article")).toBeNull();
  expect(calls).toContainEqual({ method: "POST", path: "/work/job%3Aj2/mark", body: { mark: "hidden" } });
  await userEvent.click(screen.getByRole("button", { name: "Everything" }));
  expect(screen.getByText("Go on?")).toBeTruthy();
});

test("a session's question is opened in the terminal with one press, and is then off the list", async () => {
  const asked = item("session:s1", { state: "needs_you", title: "Parser", question: "Merge?", resume: "claude --resume s1", dir: "/code/tide" });
  const { calls } = renderApp({ work: [asked], page: page("", part(asked)) }, { place: "work" });
  await userEvent.click(await screen.findByRole("button", { name: "Open it" }));
  await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.path === "/work/session%3As1/open")).toBe(true));
  expect(await screen.findByText("Nothing needs you")).toBeTruthy();
});

test("a suggested answer goes to the job, and the one field on the page is where an answer is typed", async () => {
  const { calls } = renderApp({ work: [ask], page: page("One is stuck", part(ask, { replies: ["Use tabs"] })) }, { place: "work" });
  await userEvent.click(await screen.findByRole("button", { name: "Use tabs" }));
  await waitFor(() => expect(calls).toContainEqual({ method: "POST", path: "/jobs/j1/answer", body: { text: "Use tabs", question: "Tabs?" } }));
  cleanup();
  const typed = renderApp({ work: [ask], page: page("One is stuck", part(ask)) }, { place: "work" });
  await userEvent.type(await screen.findByPlaceholderText("Your answer"), "Tabs, please{Enter}");
  // The words are the answer: they go to the job with the question it asked, the owner stays on the page, and June is not asked.
  await waitFor(() => expect(typed.calls).toContainEqual({ method: "POST", path: "/jobs/j1/answer", body: { text: "Tabs, please", question: "Tabs?" } }));
  expect(await screen.findByText("Sent to Export: Tabs, please")).toBeTruthy();
  expect(typed.calls.some((c) => c.path === "/ask")).toBe(false);
  expect(screen.queryByRole("textbox", { name: "Answer for Export" })).toBeNull();
});

test("a step that lacks something takes the words typed on the page as what was missing, and opens no chat", async () => {
  const task = item("task:3", { state: "not_started", source: "task", title: "Reply to Tomas" });
  const lacking = part(task, { tier: "later", ready: { label: "Draft the reply", text: "", note: "I need the date of the walk-through.", at } });
  const app = renderApp({ work: [task], page: page("A quiet day", lacking) }, { place: "work" });
  const { calls, store } = app;
  const field = await screen.findByPlaceholderText("Tell June what is missing");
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
  await userEvent.type(await screen.findByPlaceholderText("Tell June what is missing"), "Friday{Enter}");
  await waitFor(() => expect(front.calls).toContainEqual({ method: "POST", path: "/work/task%3A3/step", body: { label: "Draft the reply", told: "Friday" } }));
  expect(front.calls.some((c) => c.path === "/ask")).toBe(false);
});

test("the page at rest names June's own running jobs, two by name and the rest as a count, and a press opens everything", async () => {
  const job = (n: number, title: string) => item(`job:r${n}`, { source: "job", running: true, title });
  const jobs = [job(1, "Restore the backup"), job(2, "Write the picker tests"), job(3, "Tidy the exports")];
  const session = item("session:mine", { running: true, title: "My own session" });
  renderApp({ work: [...jobs, session], page: page("A quiet day") }, { place: "work" });
  await userEvent.click(await screen.findByRole("button", { name: /Restore the backup · Write the picker tests · 1 more/ }));
  expect(await screen.findByRole("region", { name: "Everything" })).toBeTruthy();
  cleanup();
  renderApp({ work: [session], page: page("A quiet day") }, { place: "work" });
  await screen.findByText("A quiet day");
  expect(screen.queryByText(/My own session/)).toBeNull();
});

test("more that waits is reached by one button under the card and by Left and Right, but not while words are in the field", async () => {
  const more = [2, 3].map((n) => item(`job:j${n}`, { state: "needs_you", source: "job", title: `Job ${n}`, question: "Go on?", asks: true }));
  renderApp({ work: [ask, ...more], page: page("", part(ask), ...more.map((m) => part(m))) }, { place: "work" });
  const front = (name: string) => screen.findByRole("heading", { name });
  await front("About Export");
  await userEvent.click(screen.getByRole("button", { name: "2 more wait" }));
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
  const field = screen.getByPlaceholderText("Your answer");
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
  await userEvent.click(screen.getByRole("button", { name: "Undo" }));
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
  // An approval the daemon refuses brings the review back in front, with the reason.
  const refusing = renderApp({ work: [ready], page: page("", part(ready)) }, { place: "work" });
  const daemon = globalThis.fetch;
  vi.stubGlobal("fetch", async (input: Request | string, init?: RequestInit) => ((typeof input === "string" ? input : input.url).endsWith("/approve") ? new Response("The pull request has new commits since the review.", { status: 409 }) : daemon(input, init)));
  await userEvent.click(await screen.findByRole("button", { name: "Approve #7" }));
  expect(await screen.findByText("The pull request has new commits since the review.", {}, { timeout: HOLD_MS + 2000 })).toBeTruthy();
  expect(await screen.findByRole("button", { name: "Approve #7" })).toBeTruthy();
  expect(refusing.calls.length).toBeGreaterThan(0);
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
  await waitFor(() => expect(third.calls).toContainEqual({ method: "POST", path: "/work/session%3As1/say", body: { text: "Yes, merge", question: "Merge it?" } }));
  expect(await screen.findByText("Sent to Tide fix: Yes, merge")).toBeTruthy();
  cleanup();
  // What it was refused is allowed by a press that carries only the question shown.
  const refused = { ...asks, question: "It wants to run this, and needs your yes:\nrm -r labels", allow: true };
  const fourth = renderApp({ work: [refused], page: page("", part(refused)) }, { place: "work" });
  await userEvent.click(await screen.findByRole("button", { name: "Allow" }));
  await waitFor(() => expect(fourth.calls).toContainEqual({ method: "POST", path: "/work/session%3As1/allow", body: { question: refused.question } }));
  expect(await screen.findByText("Allowed for Tide fix")).toBeTruthy();
  expect(fourth.calls.some((c) => c.path.endsWith("/say"))).toBe(false);
  cleanup();
  // The same session once it no longer takes an answer: only the way to open it, and the field is June's again.
  renderApp({ work: [{ ...asks, say: false }], page: page("", part(asks, { replies: ["Yes, merge"] })) }, { place: "work" });
  expect(await screen.findByRole("button", { name: "Open it" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Yes, merge" })).toBeNull();
  expect(screen.queryByPlaceholderText("Your answer")).toBeNull();
  expect(screen.getByText("June cannot reach this session.")).toBeTruthy();
});

test("an answer typed under a row goes with the question it was begun under, and is cleared once it may have arrived", async () => {
  const asks = item("session:s1", { state: "needs_you", title: "Tide fix", question: "Merge it?", say: true });
  const { calls, store } = renderApp({ work: [asks], page: page("", part(asks)) }, { place: "work" });
  await userEvent.click(await screen.findByRole("button", { name: "Everything" }));
  await userEvent.click(screen.getByRole("button", { name: "Merge it?" }));
  const field = screen.getByRole("textbox", { name: "Answer for Tide fix" }) as HTMLInputElement;
  await userEvent.type(field, "Yes");
  act(() => void store.dispatch(juneApi.util.updateQueryData("work", 7, (w) => void (w.items[0].question = "Delete it?"))));
  const daemon = globalThis.fetch;
  vi.stubGlobal("fetch", async (input: Request | string, init?: RequestInit) => {
    const url = typeof input === "string" ? input : input.url;
    if (url.includes("/work?")) return Response.json({ items: [{ ...asks, question: "Delete it?" }], page: page("", part(asks)) });
    const sent = typeof input !== "string" && url.endsWith("/say") ? await input.clone().json() : undefined;
    const done = await daemon(input, init);
    // As the daemon does: an old question is refused, and here the send of a current one ends uncertain.
    return sent ? new Response("June did not send that: the question changed.", { status: sent.question === "Delete it?" ? 500 : 409 }) : done;
  });
  await userEvent.type(field, "{Enter}");
  expect(await screen.findByText("June did not send that: the question changed.")).toBeTruthy();
  expect(field.value).toBe("Yes");
  // Sent again it is for the question now shown, and words that may have arrived are not kept.
  await userEvent.type(field, "{Enter}");
  await waitFor(() => expect(field.value).toBe(""));
  expect(calls.filter((c) => c.path.endsWith("/say")).map((c) => c.body)).toEqual([{ text: "Yes", question: "Merge it?" }, { text: "Yes", question: "Delete it?" }]);
});

test("a job's question with choices takes typed words from the one field on the page", async () => {
  const { calls } = renderApp({ work: [ask], page: page("", part(ask, { replies: ["Use tabs"] })) }, { place: "work" });
  await userEvent.type(await screen.findByPlaceholderText("Your answer"), "Neither{Enter}");
  await waitFor(() => expect(calls).toContainEqual({ method: "POST", path: "/jobs/j1/answer", body: { text: "Neither", question: "Tabs?" } }));
  expect(calls.some((c) => c.path === "/ask")).toBe(false);
  expect(screen.queryByRole("textbox", { name: "Answer for Export" })).toBeNull();
});

test("words begun under one thing answer nothing once another has taken its place", async () => {
  const other = item("job:j2", { state: "needs_you", source: "job", title: "Parser", question: "Merge?", asks: true });
  const { calls, store } = renderApp({ work: [ask, other], page: page("", part(ask), part(other)) }, { place: "work" });
  const field = await screen.findByPlaceholderText("Your answer");
  await userEvent.type(field, "Tabs");
  // The first is answered elsewhere, so the list comes back without it.
  act(() => void store.dispatch(juneApi.util.updateQueryData("work", 7, (w) => void w.items.splice(0, 1))));
  expect(await screen.findByRole("heading", { name: "About Parser" })).toBeTruthy();
  await userEvent.type(field, "{Enter}");
  // The question the words were for is gone from the front, so they answer nothing and stay in the field.
  expect(await screen.findByText(/no longer in front, so nothing was sent/)).toBeTruthy();
  expect(calls.some((c) => c.method === "POST" && (c.path.startsWith("/jobs/") || c.path === "/ask"))).toBe(false);
  expect((field as HTMLTextAreaElement).value).toBe("Tabs");
  // From the refusal on the words are for what is in front now, so the next Enter answers that.
  await userEvent.type(field, "{Enter}");
  await waitFor(() => expect(calls).toContainEqual({ method: "POST", path: "/jobs/j2/answer", body: { text: "Tabs", question: "Merge?" } }));
});

test("a typed answer the job refused is for the question it asks now when it is sent again", async () => {
  renderApp({ work: [ask], page: page("One is stuck", part(ask)) }, { place: "work" });
  const daemon = globalThis.fetch;
  const sent: unknown[] = [];
  vi.stubGlobal("fetch", async (input: Request | string, init?: RequestInit) => {
    const url = typeof input === "string" ? input : input.url;
    if (url.endsWith("/answer")) {
      sent.push(typeof input === "string" ? JSON.parse(String(init?.body)) : await input.clone().json());
      return new Response("it asks something else", { status: 409 });
    }
    // The job asks something else only once it has refused the first answer.
    if (!url.includes("/work?") || sent.length === 0) return daemon(input, init);
    return Response.json({ items: [{ ...ask, question: "Spaces?" }], page: page("", part(ask, { text: "It asks about spaces" })) });
  });
  const field = await screen.findByPlaceholderText("Your answer");
  await userEvent.type(field, "Tabs{Enter}");
  expect(await screen.findByText("It asks about spaces")).toBeTruthy();
  await waitFor(() => expect((field as HTMLTextAreaElement).value).toBe("Tabs"));
  await userEvent.type(field, "{Enter}");
  await waitFor(() => expect(sent).toEqual([{ text: "Tabs", question: "Tabs?" }, { text: "Tabs", question: "Spaces?" }]));
});

test("a refused answer says nothing was sent, beside the question the job asks now", async () => {
  renderApp({ work: [ask], page: page("One is stuck", part(ask, { replies: ["Use tabs"] })) }, { place: "work" });
  const daemon = globalThis.fetch;
  vi.stubGlobal("fetch", async (input: Request | string, init?: RequestInit) => {
    const url = typeof input === "string" ? input : input.url;
    if (url.endsWith("/answer")) return new Response("it asks something else", { status: 409 });
    if (!url.includes("/work?")) return daemon(input, init);
    return Response.json({ items: [{ ...ask, question: "Spaces?" }], page: page("", part(ask, { text: "It asks about spaces", replies: ["Use tabs"] })) });
  });
  await userEvent.click(await screen.findByRole("button", { name: "Use tabs" }));
  expect(await screen.findByText("It asks about spaces")).toBeTruthy();
  expect(await screen.findByText(/nothing was sent/)).toBeTruthy();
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
  act(() => void store.dispatch(ui.liveNoticeSet({ kind: "brief", id: "", title: "Brief", body: "", at: Date.now() })));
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
