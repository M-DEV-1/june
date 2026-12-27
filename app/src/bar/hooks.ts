/** The store's hooks, typed for the hover window. */

import { useLayoutEffect, useRef } from "react";
import { useDispatch, useSelector } from "react-redux";
import type { HoverStore } from "./events";
import type { Hover } from "./store";

export const useHover = useSelector.withTypes<Hover>();
export const useRun = useDispatch.withTypes<HoverStore["dispatch"]>();
/** Whether the reader asked for less motion. */
export const still = matchMedia("(prefers-reduced-motion: reduce)").matches;

/** Keeps a text field as tall as its text, up to the most its style allows. Output: the field's ref. */
export function useTall(text: string) {
  const field = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(() => {
    const el = field.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${el.scrollHeight}px`;
  }, [text]);
  return field;
}
