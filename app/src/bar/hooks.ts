/** The store's hooks, typed for the hover window. */

import { useDispatch, useSelector } from "react-redux";
import type { Hover, HoverStore } from "./store";

export const useHover = useSelector.withTypes<Hover>();
export const useRun = useDispatch.withTypes<HoverStore["dispatch"]>();
/** Whether the reader asked for less motion. */
export const still = matchMedia("(prefers-reduced-motion: reduce)").matches;
