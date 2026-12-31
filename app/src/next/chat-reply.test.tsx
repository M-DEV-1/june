// @vitest-environment jsdom

/** Tests for what the thread says around a reply. */

import { afterEach, expect, test, vi } from "vitest";
import { cleanup, screen, waitFor } from "@testing-library/react";

import type { Turn } from "./api";
import { renderApp } from "./testing";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const turn = (id: string, over: Partial<Turn>): Turn => ({ id, role: "june", text: `Answer ${id}.`, kind: "ask", evidence: [], tools: [], when: "2026-01-02T09:05:00", reason: "", ...over });

test("a reply says what June did in plain words, nothing when she did nothing, and what the bar showed stays out", async () => {
  const turns = [
    turn("0", { kind: "shown", text: "Question: An unrelated job\nItem: job:9" }),
    turn("1", { role: "you", text: "when does it arrive?" }),
    turn("2", { tools: ["query_memory", "look", "observe_screen", "some_new_tool"] }),
    turn("3", {}),
  ];
  renderApp({ conversations: [{ id: "7", title: "when does it arrive?", brain: "", updated: "2026-01-02T09:05:00", last: "" }], turns: { "7": { id: "7", title: "when does it arrive?", brain: "", turns } } }, { conversationId: "7" });
  expect(await screen.findByText(/· Searched memory, looked at the screen$/)).toBeTruthy();
  await waitFor(() => expect(document.getElementById("turn-3")?.textContent).toMatch(/^Answer 3\.\d\d:\d\dCopy$/));
  expect(screen.queryByText(/An unrelated job/)).toBeNull();
});
