/** The bar while June listens or speaks: her face, the picture of the sound, the words, and Stop. Everything it shows comes in through its props, so this file can be replaced alone. */

import { useEffect, useRef } from "react";

import { dots } from "../pixels";
import { face, type JuneState } from "../shared/faces";
import type { VoiceLine, VoiceMic, VoiceState } from "../state";
import type { LevelDetail } from "../waveform";
import { still } from "./hooks";

export type Hears = (level: LevelDetail) => void;
/** Calls with every new reading of the owner's sound and June's, each 0 to 1, until what it gives back is called. The page is not drawn again for them. */
export type Levels = (hear: Hears) => () => void;

export interface Talking {
  state: VoiceState;
  line?: VoiceLine;
  lineLate?: boolean;
  /** The line is back: whether what was said meanwhile was kept. */
  back?: "kept" | "late";
  mic?: VoiceMic;
  nothingHeard?: boolean;
  /** The last words June made out, and what she has said to them. */
  heard: string;
  said: string;
}

/** How much of what is said fits on the line. */
const WORDS_SHOWN = 34;
/** The end of a text, cut at a word, so the newest words are the ones on screen. */
export function latestWords(text: string): string {
  if (text.length <= WORDS_SHOWN) return text;
  const tail = text.slice(-WORDS_SHOWN);
  return `…${tail.slice(tail.indexOf(" ") + 1)}`;
}

/** What the line says, in which ink, with which face, and whether the lamp warns. What keeps June from hearing comes before what she heard. */
export function talkSays({ state, line, lineLate, back, mic, nothingHeard, heard, said }: Talking): { face: JuneState; words: string; mute?: boolean; lamp?: boolean } {
  if (line === "connecting") return { face: "listening", words: "Connecting…", mute: true };
  if (line === "reconnecting") return { face: "refused", words: lineLate ? "Still no line. I keep the last 15 s." : "Lost the line. Your words are kept.", lamp: true };
  if (state === "speaking") return { face: "speaking", words: latestWords(said) };
  if (state === "thinking") return { face: "thinking", words: latestWords(heard), mute: true };
  if (mic === "muted") return { face: "refused", words: "The microphone is muted.", lamp: true };
  if (mic === "silent") return { face: "refused", words: "No sound from the microphone.", lamp: true };
  if (nothingHeard) return { face: "listening", words: "I hear sound but no words yet.", lamp: true };
  if (mic === "quiet") return { face: "listening", words: "You are very quiet. Come closer.", lamp: true };
  if (back) return { face: "listening", words: back === "late" ? "Back. Say the last part again." : "Back. I have what you said." };
  // Talked over, her words stop where they were and go muted until his are made out.
  if (said) return { face: "listening", words: latestWords(said), mute: true };
  return heard ? { face: "listening", words: latestWords(heard) } : { face: "listening", words: "Listening", mute: true };
}

/** A level eased toward its newest reading: quick to rise, slower to fall. */
const ease = (from: number, to: number) => from + (to - from) * (to > from ? 0.85 : 0.26);

/** The sound as a field of dots, the owner's while June listens and hers while she speaks. */
function Sound({ state, levels }: { state: VoiceState; levels: Levels }) {
  const canvas = useRef<HTMLCanvasElement>(null);
  useEffect(() => {
    let newest: LevelDetail | undefined;
    const deaf = levels((level) => (newest = level));
    const picture = state === "speaking" ? "speak" : state === "thinking" ? "think" : "listen";
    const began = performance.now();
    let mic = 0;
    let speaker = 0;
    const draw = () => {
      if (document.hidden || !canvas.current) return;
      mic = ease(mic, newest?.mic ?? 0);
      speaker = ease(speaker, newest?.speaker ?? 0);
      dots(canvas.current, picture, still ? 0 : (performance.now() - began) / 1000, mic, speaker, 4);
    };
    draw();
    const timer = setInterval(draw, 1000 / 24);
    return () => {
      clearInterval(timer);
      deaf();
    };
  }, [state, levels]);
  return <span className="sound"><canvas ref={canvas} aria-hidden="true" /></span>;
}

export function Talk({ levels, onStop, ...talking }: Talking & { levels: Levels; onStop: () => void }) {
  const says = talkSays(talking);
  return (
    <>
      <span className="face" aria-hidden="true">{face(says.face)}</span>
      <Sound state={talking.state} levels={levels} />
      <i className={says.lamp ? "lamp a" : "lamp off"} />
      <span className={says.mute ? "words mute" : "words"} role="status" dir="auto">{says.words}</span>
      <button type="button" className="quiet" aria-label="Stop talking" onClick={(e) => (e.stopPropagation(), onStop())}>Stop</button>
    </>
  );
}
