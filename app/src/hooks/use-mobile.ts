import { useSyncExternalStore } from "react"

/** The width from which the menu stands beside the page. It is in rem, so it grows with the size of the text, and this is the only place that decides it. */
const WIDE = "(min-width: 48rem)"

const watch = (changed: () => void) => {
  const wide = window.matchMedia(WIDE)
  wide.addEventListener("change", changed)
  return () => wide.removeEventListener("change", changed)
}

/** Whether the window is too narrow for the menu beside the page, which then opens over it. */
export function useIsMobile() {
  return useSyncExternalStore(watch, () => !window.matchMedia(WIDE).matches)
}
