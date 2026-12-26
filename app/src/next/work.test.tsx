// @vitest-environment jsdom
import { act, cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";

import { OPEN_AT_KEY } from "../app/state";
import { closeNotice } from "../shared/notice";
import type { PagePart, WorkItem } from "./api";
import { ui } from "./store";
import { renderApp } from "./testing";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const at = new Date(Date.now() - 60_000).toISOString();
const item = (id: string, over: Partial<WorkItem> = {}): WorkItem => ({ id, state: "in_progress", source: "session", title: id, last_at: new Date(Date.now() - 3600_000).toISOString(), ...over });
const ask = item("job:j1", { state: "needs_you", source: "job", title: "Export", question: "Tabs?", asks: true });
const live = item("session:run", { running: true });
const part = (i: WorkItem, over: Partial<PagePart> = {}): PagePart => ({ text: `About ${i.title}`, item: i.id, tier: "now", why: ["blocks", "Stopped until you answer"], ...over });

test("every open item is one block, the first is the card, and the arrow keys walk the pile", async () => {
  const quote = item("owed:1", { state: "not_started", source: "meeting" });
  const old = item("task:2", { state: "not_started", source: "task" });
  const due = new Date(Date.now() + 90.5 * 60_000).toISOString();
  renderApp({ work: [ask, quote, live, old, item("session:d", { state: "done" })], page: { at, lead: "Hello", parts: [part(ask), part(quote, { tier: "next", why: ["time", "Due 12:00"], when: due }), part(live, { tier: "mine", why: ["june", "A session is on it"] }), part(old, { tier: "later", why: ["later", "Yours to start"] })] } }, { place: "work" });
  expect(await screen.findByRole("heading", { name: "About Export" })).toBeTruthy();
  const blocks = within(screen.getByRole("group", { name: "Everything on your list" })).getAllByRole("button");
  expect(blocks.length).toBe(4);
  expect(screen.getByText("One needs you")).toBeTruthy();
  expect(screen.getByText(/Due 12:00.*in 1h/)).toBeTruthy();
  screen.getByRole("button", { name: /^About Export/ }).focus();
  await userEvent.keyboard("{ArrowDown}{Enter}");
  expect(await screen.findByRole("heading", { name: "About owed:1" })).toBeTruthy();
});

test("after an answer the next card comes forward, and only a mark can be undone", async () => {
  const other = item("session:o", { state: "needs_you", question: "Merge?" });
  renderApp({ work: [ask, other], page: { at, lead: "Two wait", parts: [part(ask, { replies: ["Use tabs"] }), part(other, { tier: "next", why: ["waits", "Waits for your answer"] })] } }, { place: "work" });
  await userEvent.click(await screen.findByRole("button", { name: "Use tabs" }));
  const card = await screen.findByRole("heading", { name: "About session:o" });
  await waitFor(() => expect(document.activeElement).toBe(card));
  expect(screen.getByText("Sent: Use tabs")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Undo" })).toBeNull();
  await userEvent.click(screen.getByText("More"));
  await userEvent.click(screen.getByRole("button", { name: "Set aside: session:o" }));
  expect(await screen.findByRole("heading", { name: "Nothing needs you" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "Undo" })).toBeTruthy();
});

test("a suggested answer and a typed one both go to the job", async () => {
  const { calls } = renderApp({ work: [ask], page: { at, lead: "One is stuck", parts: [part(ask, { replies: ["Use tabs"] })] } }, { place: "work" });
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
    return Response.json({ items: [{ ...ask, question: "Spaces?" }], page: { at, lead: "", parts: [part(ask, { text: "Spaces?" })] } });
  });
  await userEvent.type(await screen.findByRole("textbox", { name: "Answer for Export" }), "no{Enter}");
  expect(await screen.findByText("Spaces?")).toBeTruthy();
  expect(screen.getByRole<HTMLInputElement>("textbox", { name: "Answer for Export" }).value).toBe("no");
  expect(await screen.findByText(/nothing was sent/)).toBeTruthy();
});

test("an offer starts its job", async () => {
  const { calls } = renderApp({ work: [live], page: { at, lead: "Quiet", parts: [part(live, { offer: { label: "Draft it", goal: "Draft the note", dir: "/a" } })] } }, { place: "work" });
  await userEvent.click(await screen.findByRole("button", { name: "Draft it" }));
  await waitFor(() => expect(calls).toContainEqual({ method: "POST", path: "/code", body: { goal: "Draft the note", dir: "/a" } }));
});

test("setting a question aside can be undone", async () => {
  const { calls } = renderApp({ work: [ask] }, { place: "work" });
  await userEvent.click(await screen.findByText("More"));
  await userEvent.click(screen.getByRole("button", { name: "Set aside: Export" }));
  await userEvent.click(await screen.findByRole("button", { name: "Undo" }));
  await waitFor(() => expect(calls.filter((c) => c.path === "/work/job%3Aj1/mark").map((c) => c.body)).toEqual([{ mark: "hidden" }, { mark: "" }]));
  expect(await screen.findByRole("textbox", { name: "Answer for Export" })).toBeTruthy();
});

test("a changed reply is stored before it is sent, and a chat is answered yes or no", async () => {
  const reply = item("draft:7", { state: "needs_you", source: "draft", title: "Ines: review", question: "Before Friday", draft: "Looks good" });
  const chat = item("chat:8", { state: "needs_you", source: "chat", title: "Climbing club", question: "Look after it?" });
  const { calls } = renderApp({ work: [reply, chat] }, { place: "work" });
  await userEvent.type(await screen.findByRole("textbox", { name: "Reply for Ines: review" }), "!");
  await userEvent.click(within(screen.getByRole("article")).getByRole("button", { name: "Send" }));
  await userEvent.click(await screen.findByRole("button", { name: "Yes" }));
  await screen.findByText("Yes: Climbing club");
  expect(calls.filter((c) => c.path.startsWith("/drafts/"))).toEqual([
    { method: "POST", path: "/drafts/7/reply", body: { reply: "Looks good!" } },
    { method: "POST", path: "/drafts/7/send", body: { reply: "Looks good!" } },
    { method: "POST", path: "/drafts/8/yes", body: { reply: "" } },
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
  const other = item("session:o", { state: "needs_you", title: "Parser", question: "Merge?" });
  const page = { at, lead: "Two wait", parts: [part(ask), part(other, { tier: "next", why: ["waits", "Waits for your answer"] })] };
  const target = (id: string) => localStorage.setItem(OPEN_AT_KEY, JSON.stringify({ place: "work", id }));
  target(other.id);
  renderApp({ work: [ask, other], page }, { place: "chats" });
  expect(await screen.findByRole("heading", { name: "About Parser" })).toBeTruthy();
  target(ask.id);
  window.dispatchEvent(new StorageEvent("storage", { key: OPEN_AT_KEY, newValue: "x" }));
  expect(await screen.findByRole("heading", { name: "About Export" })).toBeTruthy();
});

test("a notice closed in the bar goes from the app", async () => {
  const { store } = renderApp({ work: [ask] }, { place: "work" });
  await screen.findByRole("textbox", { name: "Answer for Export" });
  act(() => void store.dispatch(ui.liveNoticeSet({ kind: "brief", id: "", title: "Brief", body: "", at: Date.now() })));
  expect(screen.getAllByRole("group", { name: "Notice from June" }).length).toBeGreaterThan(0);
  closeNotice({ kind: "brief", id: "", title: "Brief" });
  const key = "june-notice-closed";
  act(() => void window.dispatchEvent(new StorageEvent("storage", { key, newValue: localStorage.getItem(key) })));
  expect(screen.queryByRole("group", { name: "Notice from June" })).toBeNull();
});
