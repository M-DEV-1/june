/** June's pill while the owner talks with her or dictates: the sound, the words beside it, and Stop. It opens as the wave alone, widens once when there is something to read, and keeps that size until the talk ends. */

import { useEffect, useState } from "react";

import type { Picture } from "../pixels";
import { Dots } from "./Dots";
import { createEar, STEP_MS } from "./ear";
import { sound } from "./talking";

export interface Talking {
  state: "listening" | "thinking" | "speaking" | "dictating" | "writing";
  /** The connection to the voice model, and whether it has been down for longer than the daemon keeps what is said. A dictation has none. */
  line?: "connecting" | "open" | "reconnecting";
  lineLate?: boolean;
  /** The line is back: whether what was said meanwhile was kept. */
  back?: "kept" | "late";
  mic?: "ok" | "quiet" | "silent" | "muted";
  nothingHeard?: boolean;
  /** The last thing June did for these words, while she has said nothing to them. */
  step?: string;
  /** The last words June made out, and what she has said to them. */
  heard: string;
  said: string;
  /** Both stand in full under the pill, which then does not say them too. */
  below?: boolean;
}

interface Sentence {
  words: string;
  /** Muted for words that are over, "deaf" for what keeps June from hearing, "step" for what June does now, and "wave" for what the dots say alone, so only a screen reader is told. */
  look?: "mute" | "deaf" | "step" | "wave";
}
type Case = Talking & { /** The owner has been talking and no word was made out. */ wordless: boolean };

/** Everything the pill says while talking. The first one that is true shows. What the microphone does is said only while June waits for the owner, so it never hides her answer. */
const SENTENCES: [(t: Case) => unknown, (t: Case) => Sentence][] = [
  [(t) => t.line === "connecting", () => ({ words: "Connecting…", look: "wave" })],
  [(t) => t.line === "reconnecting" && t.lineLate, () => ({ words: "Still no line. I keep the last 15 s.", look: "deaf" })],
  [(t) => t.line === "reconnecting", () => ({ words: "Lost the line. Your words are kept.", look: "deaf" })],
  [(t) => t.state === "writing", () => ({ words: "Writing your words", look: "wave" })],
  [(t) => t.state === "speaking" && t.said, (t) => ({ words: t.said })],
  [(t) => t.state === "thinking" && t.step, (t) => ({ words: t.step!, look: "step" })],
  [(t) => (t.state === "speaking" || t.state === "thinking") && t.heard, (t) => ({ words: t.heard, look: "mute" })],
  [(t) => t.state === "thinking", () => ({ words: "Thinking", look: "wave" })],
  [(t) => t.mic === "silent", () => ({ words: "No sound from the microphone.", look: "deaf" })],
  [(t) => t.mic === "muted", () => ({ words: "The microphone is muted.", look: "deaf" })],
  // The daemon raises a quiet voice, so it is worth saying only while no word of it was made out.
  [(t) => t.mic === "quiet" && !t.heard && !t.said, () => ({ words: "You are very quiet. Come closer.", look: "deaf" })],
  // The daemon also sends this for a room in which nobody talks.
  [(t) => t.nothingHeard && t.wordless, () => ({ words: "I hear sound but no words yet.", look: "deaf" })],
  [(t) => t.back, (t) => ({ words: t.back === "late" ? "Back. Say the last part again." : "Back. I have what you said." })],
  [(t) => t.said, (t) => ({ words: t.said, look: "mute" })],
  [(t) => t.heard, (t) => ({ words: t.heard })],
  [() => true, (t) => ({ words: t.state === "dictating" ? "Listening. Space or Enter ends it." : "Listening", look: "wave" })],
];
export const says = (t: Case): Sentence => SENTENCES.find(([when]) => when(t))![1](t);

/** How long words have to stand before a screen reader is given them, in milliseconds, so it reads a sentence once and not at every word. */
const SETTLED_MS = 1000;
function useSettled(text: string): string {
  const [settled, setSettled] = useState("");
  useEffect(() => {
    const timer = setTimeout(() => setSettled(text), SETTLED_MS);
    return () => clearTimeout(timer);
  }, [text]);
  return settled;
}

export function Talk({ onStop, ...now }: Talking & { onStop: () => void }) {
  const { state, line, heard, said } = now;
  const [ear] = useState(createEar);
  const [wordless, setWordless] = useState(false);
  const [wide, setWide] = useState(false);
  const sentence = says({ ...now, wordless });
  const shown = sentence.look === "wave" || (now.below && [heard, said].includes(sentence.words)) ? "" : sentence.words;
  if (shown && !wide) setWide(true);
  const px: Picture = sentence.look === "deaf" ? "deaf" : state === "thinking" || state === "writing" || line === "connecting" ? "ponder" : state === "speaking" ? "speak" : wide || shown ? "hear" : "listen";

  useEffect(() => ear.words(), [ear, heard, said]);
  useEffect(() => {
    const timer = setInterval(() => setWordless(ear.hear(sound.now.mic)), STEP_MS);
    return () => (clearInterval(timer), sound.tell({ mic: 0, speaker: 0 }));
  }, [ear]);

  return (
    <div className="pill talking" data-wide={wide}>
      <Dots px={px} />
      {wide && <span className="says" data-look={sentence.look} dir="auto" aria-hidden="true"><span>{shown}</span></span>}
      <span className="sr" role="status">{useSettled(sentence.words)}</span>
      {state !== "writing" && <button type="button" className="stop" aria-label={line ? "Stop talking" : "Stop dictating"} onClick={(e) => (e.stopPropagation(), onStop())}>Stop</button>}
    </div>
  );
}
