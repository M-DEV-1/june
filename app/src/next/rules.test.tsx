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
const section = async () => (await screen.findByRole("heading", { name: "What June has learned" })).closest("section")!;
const row = (says: string) => within(screen.getByText(says).parentElement!.parentElement!);

test("each rule can be turned off and on again, and forgotten", async () => {
  const { calls } = renderApp({ rules }, { place: "settings" });
  await section();
  for (const r of rules) {
    expect(screen.getByText(r.says)).toBeTruthy();
    const [now, next] = r.on ? ["Turn off", "Turn on"] : ["Turn on", "Turn off"];
    await userEvent.click(row(r.says).getByRole("button", { name: now }));
    await userEvent.click(await row(r.says).findByRole("button", { name: next }));
    await row(r.says).findByRole("button", { name: now });
    expect(calls.filter((c) => c.method === "POST" && c.path.startsWith(`/rules/${r.id}/`)).map((c) => c.path.split("/")[3])).toEqual(r.on ? ["off", "on"] : ["on", "off"]);
  }
  for (const r of rules) {
    await userEvent.click(row(r.says).getByRole("button", { name: "Forget" }));
    await waitFor(() => expect(screen.queryByText(r.says)).toBeNull());
    expect(calls.some((c) => c.method === "POST" && c.path === `/rules/${r.id}/forget`)).toBe(true);
  }
  expect(screen.getByText("Nothing yet. June learns from what you press and what you put off.")).toBeTruthy();
});

test("a daemon without the route gets no section", async () => {
  const { calls } = renderApp({}, { place: "settings" });
  await waitFor(() => expect(calls.some((c) => c.path === "/rules")).toBe(true));
  await screen.findByRole("heading", { name: "About June" });
  expect(screen.queryByRole("heading", { name: "What June has learned" })).toBeNull();
});
