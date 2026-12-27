/** June's bar while the owner talks with her: her face, the sound between the two, the words, and Stop. It is a stage while there is sound and one line when it has been quiet, and a line where dictated words will land. */

import { useEffect, useLayoutEffect, useRef, useState } from "react";

import { face, type JuneState } from "../shared/faces";
import type { LevelDetail } from "../waveform";
import "./talk.css";
import { createEar, createWave, NEAR, PITCH, STEP_MS, type Levels, type Look } from "./wave";

export interface Talking {
  state: "listening" | "thinking" | "speaking" | "dictating" | "writing";
  /** The connection to the voice model, and whether it has been down for longer than the daemon keeps what is said. A dictation has none. */
  line?: "connecting" | "open" | "reconnecting";
  lineLate?: boolean;
  /** The line is back: whether what was said meanwhile was kept. */
  back?: "kept" | "late";
  mic?: "ok" | "quiet" | "silent" | "muted";
  nothingHeard?: boolean;
  /** The last words June made out, and what she has said to them. */
  heard: string;
  said: string;
}

interface Sentence {
  face: JuneState;
  words: string;
  /** Muted for words that are over and for how things stand, and with the lamp for what keeps June from hearing. */
  look?: "mute" | "lamp";
}
type Case = Talking & { /** The stage is open. */ open: boolean; /** The owner has been talking and no word was made out. */ wordless: boolean };

/** Everything the bar says while talking. The first one that is true shows. What the microphone does is said only while June waits for the owner, so it never hides her answer. */
const SENTENCES: [(t: Case) => unknown, (t: Case) => Sentence][] = [
  [(t) => t.line === "connecting", () => ({ face: "listening", words: "Connecting…", look: "mute" })],
  [(t) => t.line === "reconnecting" && t.lineLate, () => ({ face: "refused", words: "Still no line. I keep the last 15 s.", look: "lamp" })],
  [(t) => t.line === "reconnecting", () => ({ face: "refused", words: "Lost the line. Your words are kept.", look: "lamp" })],
  [(t) => t.state === "writing", () => ({ face: "thinking", words: "Writing your words", look: "mute" })],
  [(t) => t.state === "speaking" && t.said, (t) => ({ face: "speaking", words: t.said })],
  [(t) => t.state === "speaking", (t) => ({ face: "speaking", words: t.heard, look: "mute" })],
  [(t) => t.state === "thinking", (t) => ({ face: "thinking", words: t.heard, look: "mute" })],
  [(t) => t.mic === "silent", () => ({ face: "refused", words: "No sound from the microphone.", look: "lamp" })],
  [(t) => t.mic === "muted", () => ({ face: "refused", words: "The microphone is muted.", look: "lamp" })],
  // The daemon raises a quiet voice, so it is worth saying only while no word of it was made out.
  [(t) => t.mic === "quiet" && !t.heard && !t.said, () => ({ face: "listening", words: "You are very quiet. Come closer.", look: "lamp" })],
  // The daemon also sends this for a room in which nobody talks.
  [(t) => t.nothingHeard && t.wordless, () => ({ face: "listening", words: "I hear sound but no words yet.", look: "lamp" })],
  [(t) => t.open && t.back, (t) => ({ face: "listening", words: t.back === "late" ? "Back. Say the last part again." : "Back. I have what you said." })],
  [(t) => t.open && t.said, (t) => ({ face: "listening", words: t.said, look: "mute" })],
  [(t) => t.open && t.heard, (t) => ({ face: "listening", words: t.heard })],
  [() => true, () => ({ face: "listening", words: "Listening", look: "mute" })],
];
export const says = (t: Case): Sentence => SENTENCES.find(([when]) => when(t))![1](t);

const SIZES = { stage: { cols: 135, rows: 11 }, line: { cols: 32, rows: 5 }, dictation: { cols: 46, rows: 5 } };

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

export function Talk({ levels, onStop, ...now }: Talking & { levels: Levels; onStop: () => void }) {
  const { state, line, mic, heard, said } = now;
  const canvas = useRef<HTMLCanvasElement>(null);
  const [wave] = useState(createWave);
  const [ear] = useState(createEar);
  const [still] = useState(() => !!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches);
  // over is the words that were on the stage when it folded, which do not come back with the next sound.
  const [{ open, wordless, over }, setSound] = useState<{ open: boolean; wordless: boolean; over?: string }>({ open: true, wordless: false });
  const words = `${heard}\n${said}`;

  const dictation = state === "dictating" || state === "writing";
  const form = dictation ? "dictation" : open ? "stage" : "line";
  const sentence = says({ ...now, open: form !== "line" && over !== words, wordless });
  const shown = dictation && state === "dictating" && sentence.look !== "lamp" ? "" : sentence.words;
  const look: Look = { ...SIZES[form], broken: !!line && line !== "open", light: state === "thinking" ? NEAR : state === "writing" ? SIZES.dictation.cols : 0, still };
  const held = state !== "listening" || look.broken || mic === "silent" || mic === "muted" || (mic === "quiet" && !heard && !said);
  const latest = useRef({ look, held: false, words });
  latest.current = { look, held: !!held, words };

  useEffect(() => ear.words(), [ear, words]);
  const was = useRef(line);
  useLayoutEffect(() => {
    if (line === "open" && was.current !== line) wave.cross();
    was.current = line;
  }, [wave, line]);
  // A change of form shows in its first frame and does not wait for the next step.
  useLayoutEffect(() => void wave.paint(canvas.current!, latest.current.look));
  useEffect(() => {
    let level: LevelDetail = { mic: 0, speaker: 0 };
    let timer = 0;
    const step = () => {
      wave.step(level);
      wave.paint(canvas.current!, latest.current.look);
      const sound = ear.hear(level, latest.current.held);
      setSound((s) => (s.open === sound.open && s.wordless === sound.wordless ? s : { ...sound, over: s.open && !sound.open ? latest.current.words : s.over }));
    };
    const run = () => {
      clearInterval(timer);
      if (!document.hidden) timer = window.setInterval(step, STEP_MS);
    };
    run();
    const off = levels((l) => (level = l));
    document.addEventListener("visibilitychange", run);
    return () => {
      off();
      clearInterval(timer);
      document.removeEventListener("visibilitychange", run);
    };
  }, [wave, ear, levels]);

  return (
    <div className="talking" data-form={form}>
      <span className="her" aria-hidden="true">{face(sentence.face)}</span>
      <canvas ref={canvas} aria-hidden="true" style={{ width: look.cols * PITCH, height: look.rows * PITCH }} />
      {sentence.look === "lamp" && <i className="warns" />}
      {shown && <span className="says" data-look={sentence.look} dir="auto" aria-hidden="true"><span>{shown}</span></span>}
      <span className="read" role="status">{useSettled(sentence.words)}</span>
      {state !== "writing" && (
        <button type="button" aria-label={dictation ? "Stop dictating" : "Stop talking"} onClick={(e) => (e.stopPropagation(), onStop())}>
          {dictation && !shown ? "Space or Enter to stop" : "Stop"}
        </button>
      )}
    </div>
  );
}
