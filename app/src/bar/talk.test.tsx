// @vitest-environment jsdom
import { act, cleanup, render, screen } from "@testing-library/react";
import { readFileSync } from "node:fs";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";

import { Provider } from "react-redux";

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
const said = (over: Partial<Talking>) => says({ ...quiet, ...over }).words;

test("one sentence shows: the line, then the microphone, then sound without words, then the words", () => {
  // Everything is wrong at once, and each thing put right uncovers the next.
  const now: Partial<Talking> = { line: "reconnecting", lineLate: true, mic: "silent", nothingHeard: true, back: "kept", said: "Two are done.", heard: "what is left" };
  const seen = [said(now)];
  for (const right of [{ lineLate: false }, { line: "open" }, { mic: "muted" }, { mic: "ok" }, { nothingHeard: false }, { back: undefined }, { said: "" }, { heard: "" }] as Partial<Talking>[]) seen.push(said(Object.assign(now, right)));
  expect(seen).toEqual(["Still no line. I keep the last 15 s.", "Lost the line. Your words are kept.", "No sound from the microphone.", "Microphone is muted", "I heard sound but no words.", "Back. I have what you said.", "Two are done.", "what is left", "Listening"]);
  expect(said({ line: "connecting", mic: "muted" })).toBe("Connecting…");
});

test("a microphone never hides June's answer, and a quiet voice is told only until a word is made out", () => {
  for (const mic of ["quiet", "silent", "muted"] as const) expect(said({ state: "speaking", mic, said: "Two are done." })).toBe("Two are done.");
  expect(said({ mic: "quiet" })).toBe("You are very quiet. Come closer.");
  expect(said({ mic: "quiet", heard: "what is left" })).toBe("what is left");
});

test("a hushed June says how to get her back in the same frame, over old words but not over a muted microphone", () => {
  expect(said({ state: "hushed", said: "Two are done.", heard: "be quiet" })).toBe("Quiet. Say June when you want me.");
  expect(said({ state: "hushed", mic: "muted" })).toBe("Microphone is muted");
});

test("words still being spoken show in the owner's place, are corrected, and the final ones replace them in the same element", () => {
  const { root, shown, now } = talk({ state: "speaking", said: "Two are done." });
  now({ hearing: "what is leaf" });
  const words = root.querySelector(".says")!;
  expect(shown()).toBe("what is leaf");
  now({ hearing: "what is left on" });
  now({ hearing: "", state: "listening", said: "", heard: "what is left on" });
  expect([shown(), root.querySelector(".says") === words]).toEqual(["what is left on", true]);
});

function talk(over: Partial<Talking> = {}) {
  const onStop = vi.fn();
  const store = createHover();
  const view = (more: Partial<Talking>) => <Provider store={store}><Talk {...quiet} {...over} {...more} onStop={onStop} /></Provider>;
  const { container, rerender } = render(view({}));
  const root = container.firstElementChild as HTMLElement;
  return { onStop, root, px: () => root.querySelector("canvas")!.dataset.px, shown: () => root.querySelector(".says")?.textContent, icon: () => root.querySelector<SVGElement>(".ico")?.dataset.icon, now: (more: Partial<Talking>) => rerender(view(more)) };
}
const pass = (steps: number) => act(() => vi.advanceTimersByTime(steps * 50));

test("every state is the same frame, with the wave, the middle and stop in their places", () => {
  const { root, px, shown, icon, now } = talk({ line: "connecting" });
  const seen = () => [px(), icon(), shown()];
  const places = () => [root.className, ...[...root.children].map((c) => c.className)];
  const first = places();
  const states: [Partial<Talking>, unknown[]][] = [
    [{ line: "open" }, ["hear", undefined, undefined]],
    [{ mic: "muted" }, ["deaf", "mic", "Microphone is muted"]],
    [{ line: "reconnecting" }, ["deaf", "line", undefined]],
    [{ heard: "what is left" }, ["hear", undefined, "what is left"]],
    [{ state: "thinking", heard: "what is left" }, ["ponder", undefined, "what is left"]],
    [{ state: "speaking", said: "Two are done." }, ["speak", undefined, "Two are done."]],
  ];
  expect(seen()).toEqual(["ponder", undefined, undefined]);
  for (const [state, want] of states) {
    now({ line: "open", ...state });
    expect([seen(), places()]).toEqual([want, first]);
  }
});

test("the frame has one size, and its words have room for the newest two lines", () => {
  const css = readFileSync("src/styles.css", "utf8");
  const rule = (of: string) => css.split("\n").find((l) => l.startsWith(`${of} {`))!;
  expect(rule(".pill.frame")).toContain("width: 360px; height: 46px;");
  const says = rule(".says");
  expect(Number(says.match(/max-height: (\d+)px/)![1])).toBe(2 * Number(says.match(/line-height: (\d+)px/)![1]));
  // The end of the text is what stays.
  expect(says).toContain("justify-content: flex-end; overflow: hidden;");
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

test.each([{ line: "connecting" }, {}, { heard: "what is left" }, { state: "thinking" }, { state: "speaking", said: "Two are done." }, { line: "reconnecting" }, { mic: "muted" }, { mic: "silent" }, { mic: "quiet" }, { line: undefined, state: "dictating" }] as Partial<Talking>[])("stop is there, labelled, for the keyboard and the pointer: %o", async (over) => {
  const { onStop } = talk(over);
  await userEvent.tab();
  const stop = screen.getByRole("button", { name: /^Stop (talking|dictation)$/ });
  expect(document.activeElement).toBe(stop);
  await userEvent.keyboard("{Enter}");
  await userEvent.click(stop);
  expect(onStop).toHaveBeenCalledTimes(2);
});

test("dictated words being written have nothing left to stop", () => {
  const { px } = talk({ line: undefined, state: "writing" });
  expect([px(), screen.queryByRole("button")]).toEqual(["ponder", null]);
});
