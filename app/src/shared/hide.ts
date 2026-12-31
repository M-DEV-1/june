/** When June's bar leaves the screen, and the one localStorage key both windows keep that choice under: the Settings page writes it and the bar reads it. */

/** "calls" hides it while a call is recorded, "always" until the hotkey brings it or a notice has something to say. */
export type Hide = "never" | "calls" | "always";

export const HIDE_KEY = "june-bar-hides";

/** The stored choice, "never" when none is stored or storage is blocked. */
export function readHide(): Hide {
  try {
    const kept = localStorage.getItem(HIDE_KEY);
    return kept === "calls" || kept === "always" ? kept : "never";
  } catch {
    return "never";
  }
}

export function storeHide(hide: Hide): void {
  try {
    localStorage.setItem(HIDE_KEY, hide);
  } catch {
    /* storage blocked */
  }
}
