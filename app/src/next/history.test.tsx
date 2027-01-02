// @vitest-environment jsdom
/** Tests for the History page: the one list, the keys that walk it, and asking again. */

import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";

import type { ConversationSummary, Turn } from "./api";
import { renderApp } from "./testing";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const chat = (n: number): ConversationSummary => ({ id: `c${n}`, title: `Chat ${n}`, brain: "", last: "", updated: new Date(Date.now() - n * 60_000).toISOString() });

test("a list of thousands draws a part of itself, and Down from the search walks it row by row", async () => {
  const { store } = renderApp({ conversations: Array.from({ length: 3000 }, (_, n) => chat(n)) }, { place: "history" });
  await screen.findByRole("button", { name: /^Chat 0/ });
  expect(screen.getAllByRole("button", { name: /^Chat \d/ }).length).toBeLessThan(100);
  await userEvent.type(screen.getByRole("searchbox", { name: "Search" }), "Chat 29");
  await waitFor(() => expect(screen.queryByRole("button", { name: /^Chat 0/ })).toBeNull());
  await userEvent.keyboard("{ArrowDown}{ArrowDown}");
  expect(store.getState().ui.conversationId).toBe("c290");
});

test("Try again asks the question June could not answer, in the same chat", async () => {
  const turn = (id: string, over: Partial<Turn>): Turn => ({ id, role: "june", text: "", kind: "ask", evidence: [], tools: [], when: new Date().toISOString(), reason: "", ...over });
  const turns = [turn("1", { role: "you", text: "which fare?" }), turn("2", { kind: "error", text: "503", reason: "The model was too busy to answer." }), turn("3", { role: "you", text: "something else" })];
  const { calls } = renderApp({ conversations: [chat(0)], turns: { c0: { id: "c0", title: "Chat 0", brain: "", turns } } }, { conversationId: "c0" });
  fireEvent.click(await screen.findByRole("button", { name: "Try again" }));
  await waitFor(() => expect(calls.find((c) => c.path === "/ask")?.body).toMatchObject({ question: "which fare?", conversation_id: "c0" }));
});

test("a thing a day raised reads as done at the press, and is open again when June refuses it", async () => {
  const date = "2026-01-02";
  renderApp({ days: [{ date, title: "", has_page: true, seen: 1, meetings: 0, meeting_minutes: 0 }], pages: { [date]: { date, page: "A quiet day.", tasks: [{ id: "t1", title: "Send the file", done: false }] } } } as unknown as Parameters<typeof renderApp>[0], { place: "days" });
  const press = await screen.findByRole("button", { name: "Mark Send the file done" });
  const daemon = globalThis.fetch;
  let refuse = () => {};
  vi.stubGlobal("fetch", (input: Request | string, init?: RequestInit) => {
    const url = typeof input === "string" ? input : input.url;
    return url.endsWith("/done") ? new Promise<Response>((r) => (refuse = () => r(new Response("", { status: 500 })))) : daemon(input, init);
  });
  fireEvent.click(press);
  expect(await screen.findByText("Send the file, done")).toBeTruthy();
  refuse();
  expect(await screen.findByRole("button", { name: "Mark Send the file done" })).toBeTruthy();
  expect(await screen.findByText("Could not change that task")).toBeTruthy();
});
