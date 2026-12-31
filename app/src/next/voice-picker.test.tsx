// @vitest-environment jsdom
import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import { renderApp } from "./testing";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const voice = (id: string, name: string, accent: string, gender: string) => ({ id, name, language: id.slice(0, 5), accent, gender, pitch: "low", description: "" });
const voiceLibrary = [voice("en-in-podcaster-4", "Podcaster 4", "Indian English", "female"), voice("en-gb-narrator-2", "Narrator 2", "London English", "male")];
const canned = (library: boolean) => ({ voiceLibrary, voices: [{ name: "Kore", trait: "Firm", current: true, studio: true }], models: [{ name: "a", label: "Model A", trait: "", current: true, library }, { name: "b", label: "Model B", trait: "", current: false, library: true }] });

test("searching the library and switching to a voice", async () => {
  const { calls } = renderApp(canned(true), { place: "settings" });
  fireEvent.click(await screen.findByRole("button", { name: "Voice" }));
  fireEvent.change(screen.getByRole("searchbox", { name: "Search voices" }), { target: { value: "indian female" } });
  expect(screen.queryByText("Narrator 2")).toBeNull();
  fireEvent.click(await screen.findByText("Podcaster 4"));
  await waitFor(() => expect(screen.getByRole("button", { name: "Voice" }).textContent).toBe("Podcaster 4, Indian English, female"));
  expect(calls.some((c) => c.method === "POST" && c.path === "/voices")).toBe(true);
});

test("a model that cannot speak library voices lists the studio ones and offers the switch", async () => {
  renderApp(canned(false), { place: "settings" });
  fireEvent.click(await screen.findByRole("button", { name: "Voice" }));
  expect(screen.getAllByRole("button", { name: "Play Kore" })).toHaveLength(2);
  expect(screen.queryByText("Narrator 2")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Switch to Model B" }));
  expect(await screen.findByText("Narrator 2")).toBeTruthy();
});

test("a search matches the start of a word, and Escape closes", async () => {
  renderApp(canned(true), { place: "settings" });
  fireEvent.click(await screen.findByRole("button", { name: "Voice" }));
  await screen.findByText("Narrator 2");
  const search = screen.getByRole("searchbox", { name: "Search voices" });
  fireEvent.change(search, { target: { value: "male" } });
  expect(screen.getByText("Narrator 2")).toBeTruthy();
  expect(screen.queryByText("Podcaster 4")).toBeNull();
  fireEvent.keyDown(search, { key: "Escape" });
  expect(screen.queryByRole("searchbox", { name: "Search voices" })).toBeNull();
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "Voice" }));
});

test("a refused switch goes back to the voice in use", async () => {
  const { calls } = renderApp({ ...canned(true), fails: ["POST /voices"] }, { place: "settings" });
  fireEvent.click(await screen.findByRole("button", { name: "Voice" }));
  fireEvent.click(await screen.findByText("Podcaster 4"));
  await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.path === "/voices")).toBe(true));
  await waitFor(() => expect(screen.getByRole("button", { name: "Voice" }).textContent).toBe("Kore"));
});
