/** The one shape that means "June is busy": the bar's moving dots, small, beside the words that say what is busy. */

import { useEffect, useRef } from "react";

import { dots } from "../pixels";

/** How often the dots are redrawn, in milliseconds. */
const TICK_MS = 100;

/** A small field of moving dots, held on one frame for a reader who asked for less motion and not drawn while the page is hidden. Input: what a screen reader is told. Output: the canvas, named as an image. */
export function WorkingDots({ label = "June is working" }: { label?: string }) {
  const canvas = useRef<HTMLCanvasElement>(null);
  useEffect(() => {
    const still = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    const draw = () => canvas.current && !document.hidden && dots(canvas.current, "act", still ? 0.6 : Date.now() / 1000);
    draw();
    if (still) return;
    const id = setInterval(draw, TICK_MS);
    return () => clearInterval(id);
  }, []);
  return <canvas ref={canvas} role="img" aria-label={label} className="shrink-0 opacity-70" />;
}
