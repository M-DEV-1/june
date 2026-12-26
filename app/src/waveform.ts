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
