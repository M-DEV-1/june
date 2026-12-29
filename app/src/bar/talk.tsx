/** June's frame while the owner talks, dictates or records a call: the sound at the left, at most the newest two lines of words, and stop. It is one size from start to end. */

import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";

import { dots, type Picture } from "../pixels";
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
  /** A call is being recorded at the same time. */
  recording?: boolean;
  /** Something waits for the owner, which shows when the talk ends. */
  waits?: boolean;
  /** The last words June made out, and what she has said to them. */
  heard: string;
  said: string;
}

interface Sentence {
  words: string;
  /** Muted for words that are over, and "deaf" for what keeps June from hearing. */
  look?: "mute" | "deaf";
  /** The crossed-out microphone or signal before the words. */
  icon?: "mic" | "line";
  /** The dots or the icon say it alone, so only a screen reader is told the words. */
  unseen?: boolean;
}
type Case = Talking & { /** The owner has been talking and no word was made out. */ wordless: boolean };

/** Everything the frame says while talking. The first one that is true shows. What the microphone does is said only while June waits for the owner, so it never hides her answer. */
const SENTENCES: [(t: Case) => unknown, (t: Case) => Sentence][] = [
  [(t) => t.line === "connecting", () => ({ words: "Connecting…", unseen: true })],
  [(t) => t.line === "reconnecting" && t.lineLate, () => ({ words: "Still no line. I keep the last 15 s.", look: "deaf", icon: "line" })],
  [(t) => t.line === "reconnecting", () => ({ words: "Lost the line. Your words are kept.", look: "deaf", icon: "line", unseen: true })],
  [(t) => t.state === "writing", () => ({ words: "Writing your words", unseen: true })],
  [(t) => t.state === "speaking" && t.said, (t) => ({ words: t.said })],
  [(t) => (t.state === "speaking" || t.state === "thinking") && t.heard, (t) => ({ words: t.heard, look: "mute" })],
  [(t) => t.state === "thinking", () => ({ words: "Thinking", unseen: true })],
  [(t) => t.mic === "silent", () => ({ words: "No sound from the microphone.", look: "deaf", icon: "mic" })],
  [(t) => t.mic === "muted", () => ({ words: "Microphone is muted", look: "deaf", icon: "mic" })],
  // The daemon raises a quiet voice, so it is worth saying only while no word of it was made out.
  [(t) => t.mic === "quiet" && !t.heard && !t.said, () => ({ words: "You are very quiet. Come closer.", look: "deaf" })],
  // The daemon also sends this for a room in which nobody talks.
  [(t) => t.nothingHeard && t.wordless, () => ({ words: "I hear sound but no words yet.", look: "deaf" })],
  [(t) => t.back === "late", () => ({ words: "Back. Say the last part again." })],
  [(t) => t.back, () => ({ words: "Back. I have what you said.", unseen: true })],
  [(t) => t.said, (t) => ({ words: t.said, look: "mute" })],
  [(t) => t.heard, (t) => ({ words: t.heard })],
  [() => true, (t) => ({ words: t.state === "dictating" ? "Listening. Space or Enter ends it." : "Listening", unseen: true })],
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

const ICONS = {
  mic: <><rect x="5" y="1.5" width="4" height="7" rx="2" /><path d="M2.8 6.8a4.2 4.2 0 0 0 8.4 0M7 11v1.8M1.5 1.5l11 11" /></>,
  line: <><path d="M1.6 5.4a8 8 0 0 1 10.8 0M3.7 7.7a5 5 0 0 1 6.6 0M1.5 1.5l11 11" /><circle cx="7" cy="10.6" r=".6" /></>,
};

/** The one stop button, a ring with a square in June's dots. It is still, so it is drawn when it comes up and again only when the theme or the pixel ratio changes. */
export function Stop({ label, onStop }: { label: string; onStop: () => void }) {
  const canvas = useRef<HTMLCanvasElement>(null);
  useLayoutEffect(() => {
    const paint = () => dots(canvas.current!, "stop", 0);
    paint();
    const themed = new MutationObserver(paint);
    themed.observe(document.documentElement, { attributeFilter: ["data-theme"] });
    // A query holds for one pixel ratio, so each change asks again for the new one.
    let ratio: MediaQueryList;
    const rescaled = () => (paint(), watch());
    const watch = () => (ratio = matchMedia(`(resolution: ${devicePixelRatio}dppx)`)).addEventListener?.("change", rescaled, { once: true });
    watch();
    return () => (themed.disconnect(), ratio.removeEventListener?.("change", rescaled));
  }, []);
  return <button type="button" className="stop" aria-label={label} onClick={(e) => (e.stopPropagation(), onStop())}><canvas ref={canvas} aria-hidden="true" /></button>;
}

/** The fixed frame: the dots in their own place, then the middle, then what can be pressed. */
export const Frame = ({ dots, children }: { dots: ReactNode; children: ReactNode }) => <><span className="wave">{dots}</span><span className="mid">{children}</span></>;

export function Talk({ onStop, ...now }: Talking & { onStop: () => void }) {
  const { state, line, heard, said, recording, waits } = now;
  const [ear] = useState(createEar);
  const [wordless, setWordless] = useState(false);
  const sentence = says({ ...now, wordless });
  const shown = sentence.unseen ? "" : sentence.words;
  const px: Picture = sentence.look === "deaf" ? "deaf" : state === "thinking" || state === "writing" || line === "connecting" ? "ponder" : state === "speaking" ? "speak" : "hear";

  useEffect(() => ear.words(), [ear, heard, said]);
  useEffect(() => {
    const timer = setInterval(() => setWordless(ear.hear(sound.now.mic)), STEP_MS);
    return () => (clearInterval(timer), sound.tell({ mic: 0, speaker: 0 }));
  }, [ear]);

  return (
    <div className="pill frame">
      <Frame dots={<Dots px={px} recording={recording} />}>
        {sentence.icon && <svg className="ico" viewBox="0 0 14 14" data-icon={sentence.icon} aria-hidden="true">{ICONS[sentence.icon]}</svg>}
        {shown && <span className="says" data-look={sentence.look} data-roll={[heard, said].includes(shown) || undefined} dir="auto" aria-hidden="true"><span>{shown}</span></span>}
      </Frame>
      <span className="sr" role="status">{useSettled(sentence.words)}</span>
      {/* Each of these has a place of its own, so it is said once when it becomes true and not before every sentence. */}
      <span className="sr" aria-live="polite">{useSettled(recording ? "The call is being recorded." : "")}</span>
      <span className="sr" aria-live="polite">{useSettled(waits ? "Something waits for you." : "")}</span>
      {waits && <span className="waiting"><Dots px="wait" /></span>}
      {state !== "writing" && <Stop label={line ? "Stop talking" : "Stop dictation"} onStop={onStop} />}
    </div>
  );
}
