// @vitest-environment jsdom

/** Tests for the learned rules in Settings. */

import { afterEach, expect, test, vi } from "vitest";
import { cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import { renderApp } from "./testing";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const rules = [
  { id: 7, says: "No banner for sessions in lantern.", on: true },
  { id: 4, says: "Reviews for acme/widgets are not made ahead.", on: false },
];
/** Opens "What June does on its own" from the first page of Settings. */
const openOwn = async () => userEvent.click(await screen.findByRole("button", { name: "What June does on its own" }));
const rowOf = (says: string) => within(screen.getByText(says).closest("li")!);

test("each rule can be turned off and on again, and forgotten", async () => {
  const { calls } = renderApp({ rules }, { place: "settings" });
  await openOwn();
  for (const r of rules) {
    const toggle = () => screen.getByRole("switch", { name: r.says });
    await waitFor(() => expect(toggle().getAttribute("aria-checked")).toBe(String(r.on)));
    await userEvent.click(toggle());
    await waitFor(() => expect(toggle().getAttribute("aria-checked")).toBe(String(!r.on)));
    await userEvent.click(toggle());
    await waitFor(() => expect(toggle().getAttribute("aria-checked")).toBe(String(r.on)));
    expect(calls.filter((c) => c.method === "POST" && c.path.startsWith(`/rules/${r.id}/`)).map((c) => c.path.split("/")[3])).toEqual(r.on ? ["off", "on"] : ["on", "off"]);
  }
  for (const r of rules) {
    await userEvent.click(rowOf(r.says).getByRole("button", { name: "Forget" }));
    await waitFor(() => expect(screen.queryByText(r.says)).toBeNull());
    expect(calls.some((c) => c.method === "POST" && c.path === `/rules/${r.id}/forget`)).toBe(true);
  }
  expect(screen.getByText("Nothing yet. June learns from what you press and what you put off.")).toBeTruthy();
});

test("a daemon without the route gets no section", async () => {
  const { calls } = renderApp({}, { place: "settings" });
  await openOwn();
  await waitFor(() => expect(calls.some((c) => c.path === "/rules")).toBe(true));
  await screen.findByRole("heading", { name: /At a time/ });
  expect(screen.queryByRole("heading", { name: /Learned from you/ })).toBeNull();
});

const habits = [
  { id: 2, says: "The orders due today", where: "shop.example.com", when: "every day at 7:45", state: "offered" as const },
  { id: 1, says: "Notes on new pull requests", where: "code.example.com", when: "every day at 9:15", state: "on" as const },
];

test("an offer at rest is answered by one press, Yes or No", async () => {
  for (const [name, route] of [["Yes", "yes"], ["No", "no"]]) {
    const { calls } = renderApp({ habits }, { place: "work" });
    const card = within(await screen.findByRole("region", { name: "June's offer" }));
    expect(card.getByText("You use shop.example.com often. I could do this for you:")).toBeTruthy();
    expect(card.getByText("Shall I do it every day at 7:45?")).toBeTruthy();
    await userEvent.click(card.getByRole("button", { name }));
    await waitFor(() => expect(screen.queryByRole("region", { name: "June's offer" })).toBeNull());
    expect(calls.filter((c) => c.method === "POST").map((c) => c.path)).toContain(`/habits/2/${route}`);
    cleanup();
  }
});

test("something that needs the owner comes before an offer", async () => {
  const ask = { id: "job:j1", state: "needs_you" as const, source: "job" as const, title: "Export", question: "Tabs?", asks: true, last_at: new Date().toISOString() };
  const page = { at: ask.last_at, lead: "One is stuck", needs: [ask.id], parts: [{ item: ask.id, tier: "now" as const, text: "About Export", why: ["blocks", "Stopped until you answer"] as ["blocks", string] }] };
  renderApp({ habits, work: [ask], page }, { place: "work" });
  await screen.findByRole("heading", { name: "About Export" });
  expect(screen.queryByRole("region", { name: "June's offer" })).toBeNull();
});

test("Settings lists the habits that are on, to turn off or forget", async () => {
  const { calls } = renderApp({ rules: [], habits }, { place: "settings" });
  await openOwn();
  await screen.findByText(habits[1].says);
  expect(screen.queryByText(habits[0].says)).toBeNull();
  await userEvent.click(screen.getByRole("switch", { name: habits[1].says }));
  await waitFor(() => expect(screen.queryByText(habits[1].says)).toBeNull());
  expect(calls.some((c) => c.method === "POST" && c.path === "/habits/1/off")).toBe(true);
});

test("a refused change goes back", async () => {
  renderApp({ rules, fails: ["POST /rules/7/off"] }, { place: "settings" });
  await openOwn();
  const toggle = await screen.findByRole("switch", { name: rules[0].says });
  await userEvent.click(toggle);
  await waitFor(() => expect(toggle.getAttribute("aria-checked")).toBe("true"));
});
