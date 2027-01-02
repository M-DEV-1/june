// @vitest-environment jsdom

/** Tests for the Meetings page: what a recording without minutes says and offers, and the transcript with its sound. */

import { afterEach, expect, test, vi } from "vitest";
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";

import type { Meeting } from "./api";
import { renderApp } from "./testing";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const recording = (over: Partial<Meeting>): Meeting => ({ id: "m1", title: "Weekly", when: "2026-01-02T09:00:00Z", duration_s: 600, minutes: "# Weekly\nAll went well.", attendees: [], recording: "r1", state: "", has_transcript: true, has_sound: true, can_retry: false, ...over });
const lines = Array.from({ length: 500 }, (_, i) => ({ at_s: Math.floor(i / 2) * 20, speaker: i % 2 ? "me" : "call:S2", text: `Words ${i}.` }));

test("a recording without minutes says so at once and one press has June try again", async () => {
  const { calls } = renderApp({ meetings: [recording({ id: "r1", title: "", minutes: "", state: "no_minutes", can_retry: true, why: "The model was busy." })] }, { place: "meetings" });
  expect(await screen.findByText(/could not write the minutes\. The model was busy\./)).toBeTruthy();
  expect(screen.queryByRole("button", { name: /^Delete/ })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(await screen.findByText("June is writing this up.")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Try again" })).toBeNull();
  expect(calls.some((c) => c.method === "POST" && c.path === "/recordings/r1/retry")).toBe(true);
});

test("the transcript is read when opened, drawn in part, and a pressed line plays from its second and stops", async () => {
  const { calls } = renderApp({ meetings: [recording({})], transcripts: { r1: lines } }, { place: "meetings" });
  const daemon = globalThis.fetch;
  const asked: string[] = [];
  vi.stubGlobal("fetch", (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input instanceof Request ? input.url : input);
    if (!url.includes("/sound")) return daemon(input, init);
    asked.push(url.split("from=")[1]);
    return Promise.resolve(new Response(new ArrayBuffer(8)));
  });
  let closed = 0;
  vi.stubGlobal(
    "AudioContext",
    class {
      currentTime = 0;
      destination = {};
      decodeAudioData = async () => ({ duration: 10 });
      createBufferSource = () => ({ connect() {}, start() {} });
      close = async () => void closed++;
    },
  );
  const open = await screen.findByRole("button", { name: "What was said" });
  expect(calls.some((c) => c.path.endsWith("/transcript"))).toBe(false);
  fireEvent.click(open);
  const list = within(await screen.findByRole("list", { name: "Transcript" }));
  expect(list.getAllByRole("listitem").length).toBeLessThan(100);
  expect(list.getAllByText("Voice 2").length).toBeGreaterThan(1);

  // Two lines begin at the same second, and it is the pressed one that is heard.
  fireEvent.click(list.getByText("Words 6."));
  expect(within(list.getByText("Words 6.").closest("li")!).getByRole("button", { pressed: true })).toBeTruthy();
  await waitFor(() => expect(asked[0]).toBe("60"));
  fireEvent.click(list.getByText("Words 6."));
  expect(list.queryByRole("button", { pressed: true })).toBeNull();
  expect(closed).toBe(1);
});

test("with no sound output a pressed line says so and does not look as if it plays", async () => {
  renderApp({ meetings: [recording({})], transcripts: { r1: lines.slice(0, 3) } }, { place: "meetings" });
  const daemon = globalThis.fetch;
  const why = "This computer has no sound output, so nothing can be heard.";
  vi.stubGlobal("fetch", (input: Request | string, init?: RequestInit) => (String(input instanceof Request ? input.url : input).includes("/sound") ? Promise.resolve(new Response(why, { status: 503 })) : daemon(input, init)));
  vi.stubGlobal("AudioContext", class { close = async () => {}; });
  fireEvent.click(await screen.findByRole("button", { name: "What was said" }));
  fireEvent.click(await screen.findByText("Words 1."));
  expect((await screen.findByText(why)).className).not.toContain("destructive");
  expect(within(screen.getByRole("list", { name: "Transcript" })).queryByRole("button", { pressed: true })).toBeNull();
});

test("no play control where no sound is kept", async () => {
  renderApp({ meetings: [recording({ has_sound: false })], transcripts: { r1: lines.slice(0, 3) } }, { place: "meetings" });
  fireEvent.click(await screen.findByRole("button", { name: "What was said" }));
  expect(within(await screen.findByRole("list", { name: "Transcript" })).queryAllByRole("button")).toEqual([]);
});
