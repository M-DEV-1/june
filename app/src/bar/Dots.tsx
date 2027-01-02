/** June's dots on the bar: one small canvas that repaints itself while its picture moves, and nothing else on the bar with it. */

import { useEffect, useLayoutEffect, useRef } from "react";

import { dots, pauses, PITCH, QUIET, type Feed, type Picture } from "../pixels";
import { still, useHover } from "./hooks";
import { selectAway } from "./shown";
import { sound } from "./talking";

/** Repaints a second: of the resting thread and the jobs, which can be up all day, and of everything else. */
const CALM = 8;
const LIVELY = 24;
/** The moment of a picture's movement that is shown to a reader who asked for less motion. */
const STILL_S = 0.6;
/** A level under this is no sound, so a talk's wave is left as it was drawn. */
const HEARD = 0.005;
const HEARS: Picture[] = ["hear", "speak", "record"];

/** A level eased toward its newest reading: quick to rise, slower to fall. */
const ease = (from: number, to: number) => from + (to - from) * (to > from ? 0.85 : 0.26);

/** Input: the picture, what it is about, when it began, which is when it first shows where that is not given, and where on it and when the pointer came. */
export function Dots({ px, since, came, ...about }: { px: Picture; since?: number; came?: { x: number; at: number } } & Partial<Omit<Feed, "touch">>) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const now = useRef({ px, since: since ?? Date.now(), came, about, mic: 0, speaker: 0 });
  if (now.current.px !== px) Object.assign(now.current, { px, since: since ?? Date.now() });
  Object.assign(now.current, { about, came });
  const paint = useRef(() => {
    const { px: id, since: began, came: touched, about: feed, mic, speaker } = now.current;
    const touch = touched && { dot: Math.round((touched.x - canvas.current!.getBoundingClientRect().left) / PITCH), ago: (Date.now() - touched.at) / 1000 };
    dots(canvas.current!, id, still ? STILL_S : (Date.now() - began) / 1000, { ...QUIET, ...feed, touch, mic, speaker });
  });
  const calm = (px === "rest" || px === "jobs" || px === "wait") && !came;
  const away = useHover((s) => selectAway(s) || (calm && s.alone));
  // A change shows in its first frame and does not wait for the next one.
  useLayoutEffect(() => paint.current());
  useEffect(() => {
    let timer = 0;
    let quiet = false;
    const step = () => {
      // Once the quiet thread is drawn it is left as it is until the next light, unless something waits and breathes.
      const was = quiet;
      const silent = (px === "hear" || px === "speak") && !now.current.about.recording && Math.max(sound.now.mic, sound.now.speaker, now.current.mic, now.current.speaker) < HEARD;
      quiet = silent || (px === "rest" && calm && !now.current.about.waits && pauses((Date.now() - now.current.since) / 1000));
      if (quiet && was) return;
      now.current.mic = ease(now.current.mic, sound.now.mic);
      now.current.speaker = ease(now.current.speaker, sound.now.speaker);
      paint.current();
    };
    const run = () => {
      clearInterval(timer);
      // With less motion only real sound still moves.
      if (!away && !document.hidden && (!still || HEARS.includes(px))) timer = window.setInterval(step, 1000 / (calm ? CALM : LIVELY));
    };
    run();
    document.addEventListener("visibilitychange", run);
    return () => {
      clearInterval(timer);
      document.removeEventListener("visibilitychange", run);
    };
  }, [px, calm, away]);
  return <canvas ref={canvas} aria-hidden="true" data-px={px} data-recording={about.recording || undefined} />;
}
