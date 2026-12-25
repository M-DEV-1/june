/** What the daemon says about loudness, and the braille row the windows draw while June is working. */

/** LevelDetail is the {"mic":0-1,"speaker":0-1} payload the daemon's "level" event carries in Detail (see internal/ipc/voice.go). */
export interface LevelDetail {
  mic: number;
  speaker: number;
}

/** Parses a "level" event's Detail string into the mic/speaker reading it carries. Input: the raw Detail JSON. Output: {mic, speaker}, each 0 when missing or not a number, and {mic: 0, speaker: 0} when detail is not valid JSON at all — a dropped or garbled level tick should read as silence, not throw. */
export function renderLevelEvent(detail: string): LevelDetail {
  try {
    const parsed = JSON.parse(detail);
    const mic = typeof parsed?.mic === "number" ? parsed.mic : 0;
    const speaker = typeof parsed?.speaker === "number" ? parsed.speaker : 0;
    return { mic, speaker };
  } catch {
    return { mic: 0, speaker: 0 };
  }
}

/** How long one travel of the working wave takes, in milliseconds: slow enough to read as breathing rather than loading. */
export const WORKING_PERIOD_MS = 2400;

/** One row of the braille grid for "June is working": a slow wave travelling along the row, each cell filled upward from its bottom edge by 0 to 4 dots (ROW0_LEVELS, the masks that grow from the bottom). It is the same signature as the voice grid with nothing to measure, so it is drawn from the clock alone. Input: the row's width in cells and the moment in milliseconds. Output: the row as a string of braille characters, identical for the same moment and back where it started after WORKING_PERIOD_MS. */
export function workingRow(width: number, tMs: number): string {
  const phase = (2 * Math.PI * (tMs % WORKING_PERIOD_MS)) / WORKING_PERIOD_MS;
  const samples = width * 2;
  let out = "";
  for (let x = 0; x < width; x++) {
    let cell = 0x2800;
    // A braille cell is two columns of four dots, so each cell carries two samples of the wave rather than one: the same row of characters draws twice as much of the curve, which is what takes the steps out of it.
    for (const [col, masks] of [[0, LEFT_COLUMN], [1, RIGHT_COLUMN]] as const) {
      const i = x * 2 + col;
      const wave = Math.sin((2 * Math.PI * i) / samples - phase);
      const level = Math.max(0, Math.min(4, Math.round(2 + 1.6 * wave)));
      for (let d = 0; d < level; d++) cell |= masks[d];
    }
    out += String.fromCodePoint(cell);
  }
  return out;
}

// The dots of one braille column, bottom first, so a column can be filled to its own height independently of its neighbour. Left is dots 7,3,2,1 and right is dots 8,6,5,4.
const LEFT_COLUMN = [0x40, 0x04, 0x02, 0x01];
const RIGHT_COLUMN = [0x80, 0x20, 0x10, 0x08];
