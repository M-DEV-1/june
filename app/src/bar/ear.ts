/** Tells whether the owner has been talking without June making out a word of it, from how loud the microphone is. */

/** How long one step takes, in milliseconds. It is the pace of the daemon's own readings. */
export const STEP_MS = 50;
/** The quietest level that can be a voice. */
const FLOOR = 0.057;
/** Somebody talks when most of the last readings stand clear of the room's own noise, whose level is the lowest of the last seconds. A knock is over sooner, and a fan never falls below itself. */
const LATELY = { steps: 8, of: 6 };
const ROOM = { steps: 60, times: 3 };
/** How long nobody may talk before June forgets that no word was made out, and how long the owner talks without one before she says so. */
export const FORGETS_STEPS = 8000 / STEP_MS;
export const WORDLESS_STEPS = 2000 / STEP_MS;

export function createEar() {
  const room: number[] = [];
  const lately: boolean[] = [];
  let quiet = 0;
  let wordless = 0;
  return {
    /** Takes the newest reading, one a step. Output: whether the owner has been talking without a word made out. */
    hear(mic: number): boolean {
      if (room.push(mic) > ROOM.steps) room.shift();
      if (lately.push(mic >= Math.max(FLOOR, ROOM.times * Math.min(...room))) > LATELY.steps) lately.shift();
      const talks = lately.filter(Boolean).length >= LATELY.of;
      quiet = talks ? 0 : quiet + 1;
      if (talks) wordless++;
      if (quiet >= FORGETS_STEPS) wordless = 0;
      return wordless >= WORDLESS_STEPS;
    },
    /** Words came, so the owner was understood. */
    words: () => void (quiet = wordless = 0),
  };
}
