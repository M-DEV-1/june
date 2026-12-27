// @vitest-environment jsdom
import { act, cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";

import { Provider } from "react-redux";

import { STEP_MS } from "./ear";
import { createHover } from "./events";
import { says, Talk, type Talking } from "./talk";
import { sound } from "./talking";

vi.hoisted(() => (window.matchMedia ||= (() => ({ matches: false })) as never));
beforeEach(() => void vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue(null));
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const quiet: Talking = { state: "listening", line: "open", mic: "ok", heard: "", said: "" };
const said = (over: Partial<Talking>, wordless = true) => says({ ...quiet, ...over, wordless }).words;

test("one sentence shows: the line, then the microphone, then sound without words, then the words", () => {
  // Everything is wrong at once, and each thing put right uncovers the next.
  const now: Partial<Talking> = { line: "reconnecting", lineLate: true, mic: "silent", nothingHeard: true, back: "kept", said: "Two are done.", heard: "what is left" };
  const seen = [said(now)];
  for (const right of [{ lineLate: false }, { line: "open" }, { mic: "muted" }, { mic: "ok" }, { nothingHeard: false }, { back: undefined }, { said: "" }, { heard: "" }] as Partial<Talking>[]) seen.push(said(Object.assign(now, right)));
  expect(seen).toEqual(["Still no line. I keep the last 15 s.", "Lost the line. Your words are kept.", "No sound from the microphone.", "The microphone is muted.", "I hear sound but no words yet.", "Back. I have what you said.", "Two are done.", "what is left", "Listening"]);
  expect(said({ line: "connecting", mic: "muted" })).toBe("Connecting…");
});

test("a microphone never hides June's answer, and a quiet voice is told only until a word is made out", () => {
  for (const mic of ["quiet", "silent", "muted"] as const) expect(said({ state: "speaking", mic, said: "Two are done." })).toBe("Two are done.");
  expect(said({ mic: "quiet" })).toBe("You are very quiet. Come closer.");
  expect(said({ mic: "quiet", heard: "what is left" })).toBe("what is left");
});

test("a room in which nobody talks is not told that sound came without words", () => {
  expect(said({ nothingHeard: true }, false)).toBe("Listening");
});

function talk(over: Partial<Talking> = {}) {
  const onStop = vi.fn();
  const store = createHover();
  const view = (more: Partial<Talking>) => <Provider store={store}><Talk {...quiet} {...over} {...more} onStop={onStop} /></Provider>;
  const { container, rerender } = render(view({}));
  const root = container.firstElementChild as HTMLElement;
  return { onStop, root, wide: () => root.dataset.wide === "true", px: () => root.querySelector("canvas")!.dataset.px, shown: () => root.querySelector(".says")?.textContent, now: (more: Partial<Talking>) => rerender(view(more)) };
}
const pass = (steps: number) => act(() => vi.advanceTimersByTime(steps * STEP_MS));

test("the pill opens as the wave alone, widens once for words, and stays so until the talk ends", () => {
  const { wide, px, shown, now } = talk({ line: "connecting" });
  const seen = () => [px(), wide(), shown()];
  expect(seen()).toEqual(["ponder", false, undefined]);
  now({ line: "open" });
  expect(seen()).toEqual(["listen", false, undefined]);
  now({ line: "open", mic: "muted" });
  expect(seen()).toEqual(["deaf", true, "The microphone is muted."]);
  now({ line: "open" });
  expect(seen()).toEqual(["hear", true, ""]);
  now({ line: "open", heard: "what is left" });
  expect(seen()).toEqual(["hear", true, "what is left"]);
  now({ line: "open", state: "thinking", heard: "what is left" });
  expect(seen()).toEqual(["ponder", true, "what is left"]);
  now({ line: "open", state: "speaking", said: "Two are done." });
  expect(seen()).toEqual(["speak", true, "Two are done."]);
});

test("levels alone never render, and a screen reader gets a sentence once it stands", () => {
  vi.useFakeTimers();
  const { root, now } = talk();
  pass(30);
  const changes = vi.fn();
  const watch = new MutationObserver(changes);
  watch.observe(root, { subtree: true, childList: true, characterData: true, attributes: true });
  for (let i = 0; i < 20; i++) (sound.tell({ mic: (i % 9) / 10, speaker: 0 }), pass(1));
  expect(watch.takeRecords()).toEqual([]);
  const status = screen.getByRole("status");
  expect(status.textContent).toBe("Listening");
  for (const heard of ["what", "what is", "what is left"]) (now({ heard }), pass(4));
  expect(status.textContent).toBe("Listening");
  pass(20);
  expect(status.textContent).toBe("what is left");
});

test.each([{ line: "connecting" }, {}, { heard: "what is left" }, { state: "thinking" }, { state: "speaking", said: "Two are done." }, { line: "reconnecting" }, { mic: "muted" }, { mic: "silent" }, { mic: "quiet" }, { line: undefined, state: "dictating" }] as Partial<Talking>[])("Stop is there for the keyboard and the pointer: %o", async (over) => {
  const { onStop } = talk(over);
  await userEvent.tab();
  const stop = screen.getByRole("button", { name: /^Stop (talking|dictating)$/ });
  expect(document.activeElement).toBe(stop);
  await userEvent.keyboard("{Enter}");
  await userEvent.click(stop);
  expect(onStop).toHaveBeenCalledTimes(2);
});

test("dictated words being written have nothing left to stop", () => {
  const { px } = talk({ line: undefined, state: "writing" });
  expect([px(), screen.queryByRole("button")]).toEqual(["ponder", null]);
});
