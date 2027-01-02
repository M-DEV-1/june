/** When the owner last had June's page in front of them, in the box or in the main window. Both windows are pages of the same app, so they read and write the one time in localStorage. */

/** The localStorage key the time is kept under, in milliseconds. */
export const SEEN_KEY = "june-page-seen";

/** The time the page was last shown, or 0 when it never was or storage is blocked. */
export function pageSeen(): number {
  try {
    return Number(localStorage.getItem(SEEN_KEY)) || 0;
  } catch {
    return 0;
  }
}

/** Records that the page is being shown now. */
export function markPageSeen(now = Date.now()): void {
  try {
    localStorage.setItem(SEEN_KEY, String(now));
  } catch {
    /* storage blocked */
  }
}
