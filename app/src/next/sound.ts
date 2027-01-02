/** Plays a recording from any moment in it, a few seconds at a time, so the whole of it is never held here. */

import { useCallback, useEffect, useRef, useState } from "react";

import { recordingSound } from "./api";
import { ui, useAppDispatch } from "./store";

/** How long before the sound in hand runs out the next of it is fetched, in seconds. */
const AHEAD_S = 5;

/** How long after a press the sound output is opened, in milliseconds. Opening the first one can take a tenth of a second, and the press shows before that. */
const OPEN_AFTER_MS = 30;

/** Input: the recording. Output: the second being heard, undefined while nothing plays, and what starts it from a second and what stops it. It stops by itself at the end and when the page is left. */
export function useSound(recording: string): { at?: number; play: (from: number) => void; stop: () => void } {
  const dispatch = useAppDispatch();
  const [at, setAt] = useState<number>();
  const playing = useRef<{ out?: AudioContext }>(undefined);

  const stop = useCallback(() => {
    void playing.current?.out?.close();
    playing.current = undefined;
    setAt(undefined);
  }, []);
  useEffect(() => stop, [recording, stop]);

  const play = async (from: number) => {
    stop();
    setAt(from);
    const mine: { out?: AudioContext } = {};
    playing.current = mine;
    const on = () => playing.current === mine;
    await new Promise((r) => setTimeout(r, OPEN_AFTER_MS));
    if (!on()) return;
    try {
      const out = (mine.out = new AudioContext());
      let next = from;
      let ends = 0;
      for (let bytes = await recordingSound(recording, next, true); on() && bytes; bytes = await recordingSound(recording, next, false)) {
        if (typeof bytes === "string") {
          stop();
          dispatch(ui.noticed({ text: bytes, kind: "info" }));
          return;
        }
        const sound = await out.decodeAudioData(bytes);
        if (!on()) return;
        const starts = Math.max(ends, out.currentTime);
        const source = out.createBufferSource();
        source.buffer = sound;
        source.connect(out.destination);
        source.start(starts);
        ends = starts + sound.duration;
        while (on() && out.currentTime < ends - AHEAD_S) {
          setAt(Math.max(from, Math.floor(next + out.currentTime - starts)));
          await new Promise((r) => setTimeout(r, 250));
        }
        next += Math.max(1, Math.round(sound.duration));
      }
      while (on() && out.currentTime < ends) {
        setAt(Math.floor(next + out.currentTime - ends));
        await new Promise((r) => setTimeout(r, 250));
      }
      if (on()) stop();
    } catch {
      if (!on()) return;
      stop();
      dispatch(ui.noticed({ text: "Could not play the recording", kind: "error" }));
    }
  };
  return { at, play: (from) => void play(from), stop };
}
