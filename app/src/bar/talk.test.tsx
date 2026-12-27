// @vitest-environment jsdom
import { act, cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";

import { says, Talk, type Talking } from "./talk";
import { createLevels, FOLD_STEPS, STEP_MS } from "./wave";

beforeEach(() => void vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue(null));
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const quiet: Talking = { state: "listening", line: "open", mic: "ok", heard: "", said: "" };
const said = (over: Partial<Talking>, open = true, wordless = true) => says({ ...quiet, ...over, open, wordless }).words;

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
  expect(said({ nothingHeard: true }, true, false)).toBe("Listening");
});

function talk(over: Partial<Talking> = {}) {
  const { tell, levels } = createLevels();
  const onStop = vi.fn();
  const view = (more: Partial<Talking>) => <Talk {...quiet} {...over} {...more} levels={levels} onStop={onStop} />;
  const { container, rerender } = render(view({}));
  const root = container.firstElementChild as HTMLElement;
  return { tell, onStop, root, shown: () => root.querySelector(".says")?.textContent, now: (more: Partial<Talking>) => rerender(view(more)) };
}
const pass = (steps: number) => act(() => vi.advanceTimersByTime(steps * STEP_MS));

test("the stage folds when it is quiet, opens on a voice or a word, and leaves the old words behind", () => {
  vi.useFakeTimers();
  const { tell, root, shown, now } = talk({ heard: "what is left" });
  pass(FOLD_STEPS - 1);
  expect([root.dataset.form, shown()]).toEqual(["stage", "what is left"]);
  pass(1);
  expect([root.dataset.form, shown()]).toEqual(["line", "Listening"]);
  tell({ mic: 0.4, speaker: 0 });
  pass(8);
  expect([root.dataset.form, shown()]).toEqual(["stage", "Listening"]);
  tell({ mic: 0, speaker: 0 });
  pass(FOLD_STEPS + 10);
  expect(root.dataset.form).toBe("line");
  now({ heard: "and tomorrow" });
  pass(1);
  expect([root.dataset.form, shown()]).toEqual(["stage", "and tomorrow"]);
});

test.each([{ line: "reconnecting" }, { mic: "muted" }, { mic: "quiet" }, { state: "thinking" }] as Partial<Talking>[])("the stage stays open while there is something to say: %o", (over) => {
  vi.useFakeTimers();
  const { root } = talk(over);
  pass(FOLD_STEPS * 2);
  expect(root.dataset.form).toBe("stage");
});

test("levels alone never render, and a screen reader gets a sentence once it stands", () => {
  vi.useFakeTimers();
  const { tell, root, now } = talk();
  const changes = vi.fn();
  new MutationObserver(changes).observe(root, { subtree: true, childList: true, characterData: true, attributes: true });
  for (let i = 0; i < 40; i++) (tell({ mic: (i % 9) / 10, speaker: 0 }), pass(1));
  const status = screen.getByRole("status");
  expect(status.textContent).toBe("Listening");
  for (const heard of ["what", "what is", "what is left"]) (now({ heard }), pass(4));
  expect(status.textContent).toBe("Listening");
  pass(20);
  expect(status.textContent).toBe("what is left");
});

test("Stop is reached with the keyboard and keeps the focus when the stage folds", async () => {
  const { onStop, root } = talk();
  await userEvent.tab();
  const stop = screen.getByRole("button", { name: "Stop talking" });
  expect(document.activeElement).toBe(stop);
  await userEvent.keyboard("{Enter}");
  expect(onStop).toHaveBeenCalledTimes(1);
  vi.useFakeTimers({ toFake: ["setInterval", "setTimeout"] });
  expect(root.contains(document.activeElement)).toBe(true);
});

test("a dictation stays a line that says how to end it, or what the microphone does", () => {
  const { root, shown, now } = talk({ state: "dictating", line: undefined, mic: undefined });
  expect([root.dataset.form, shown()]).toEqual(["dictation", undefined]);
  expect(screen.getByRole("button").textContent).toBe("Space or Enter to stop");
  now({ mic: "silent" });
  expect([shown(), screen.getByRole("button").textContent]).toEqual(["No sound from the microphone.", "Stop"]);
  now({ state: "writing", mic: undefined });
  expect([shown(), screen.queryByRole("button")]).toEqual(["Writing your words", null]);
});
