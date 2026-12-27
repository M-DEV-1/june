// @vitest-environment jsdom
import { cleanup, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";

import { renderApp } from "./testing";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("Menu opens every place at any width: over the page where the text leaves no room beside it, and beside it otherwise", async () => {
  // The window keeps its width in pixels; large text alone makes it narrow.
  for (const wide of [false, true]) {
    renderApp({}, { place: "work", wide });
    await userEvent.click(await screen.findByRole("button", { name: "Menu" }));
    const over = screen.queryByRole("dialog");
    expect(Boolean(over)).toBe(!wide);
    const menu = within(over ?? document.body);
    for (const name of ["Tasks", "Meetings", "Settings"]) expect(menu.getByRole("button", { name })).toBeTruthy();
    cleanup();
  }
});
