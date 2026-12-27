/** ?mock=voice on the dev server: a talk with made-up sound and nobody at the other end, so the talking line can be looked at with no daemon and no microphone. */

import type { HoverStore } from "./bar/events";
import { send } from "./bar/june";
import { sound } from "./bar/talking";
import type { DaemonEvent } from "./shared/wire";

/** What happens, and when, in milliseconds: the line opens, is lost and comes back, June answers and is talked over, and the microphone falls silent. */
const SCRIPT: [number, DaemonEvent["type"], string][] = [
  [0, "line", "connecting"], [700, "line", "open"], [2600, "heard", "what is left on the tide tables"], [3400, "line", "reconnecting"], [5600, "line", "open"], [7200, "heard", "for the harbour"], [8200, "state", "thinking"],
  [9400, "state", "speaking"], ...["Two tables ", "are done. ", "The third ", "still needs ", "its last ", "column."].map((words, i): [number, "said", string] => [9400 + i * 400, "said", words]), [12000, "state", "listening"],
  [13000, "nothing_heard", ""], [15000, "heard", "thanks"], [16000, "mic", "quiet"], [18000, "mic", "silent"], [20000, "mic", "muted"], [22000, "mic", "ok"],
];
const TICK_MS = 50;
const ID = "mock";

/** A made-up voice: syllables inside phrases, with gaps between them. Input: seconds. Output: a level from 0 to 1. */
const speech = (t: number) => (t % 2.8 < 2 ? 0.06 + 0.8 * Math.abs(Math.sin(t * 7.3)) ** 1.6 * (0.55 + 0.45 * Math.sin(t * 2.1 + 1)) : 0.006);

export function playVoice(store: HoverStore): void {
  const say = (type: DaemonEvent["type"], text = "") => store.dispatch(send({ kind: "voiceEvent", ev: { id: ID, type, text } }));
  store.dispatch(send({ kind: "voiceOn", id: ID }));
  let at = 0;
  const timer = setInterval(() => {
    const { voice, voiceState } = store.getState().view;
    if (voice !== ID) return clearInterval(timer);
    SCRIPT.filter(([ms]) => ms >= at && ms < at + TICK_MS).forEach(([, type, text]) => say(type, text));
    at += TICK_MS;
    const now = speech(at / 1000);
    sound.tell(voiceState === "speaking" ? { mic: 0, speaker: now } : { mic: voiceState === "listening" ? now : 0, speaker: 0 });
  }, TICK_MS);
}
