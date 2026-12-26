/** Dictation keys: holding the space bar opens the daemon's microphone, and the next press, or the daemon's own silence gate, closes it and gives back what was said. The two HTTP calls are startDictation and stopDictation in daemon.ts; this file only decides what a key means. */

/** The part of a keyboard event that decides what a key means for dictation. */
export type DictationKeyEvent = {
  key: string;
  repeat?: boolean;
  shiftKey?: boolean;
  ctrlKey?: boolean;
  altKey?: boolean;
  metaKey?: boolean;
};

/** What one key press means for dictation. Input: the key event, whether the input is empty, whether a dictation is open, and whether a stop for it is already on its way. Output: "start" for a space bar held down in an empty input, "stop" for a fresh press of the space bar, Enter or Escape while one is open, and "" otherwise, which includes any key with a modifier and any key while a stop is in flight. */
export function dictationKey(
  e: DictationKeyEvent,
  inputEmpty: boolean,
  dictating: boolean,
  stopping = false,
): "start" | "stop" | "" {
  if (e.shiftKey || e.ctrlKey || e.altKey || e.metaKey || stopping) return "";
  if (dictating) return !e.repeat && (e.key === " " || e.key === "Enter" || e.key === "Escape") ? "stop" : "";
  // Only a space bar held down starts it, so a tap is an ordinary space.
  return e.key === " " && e.repeat === true && inputEmpty ? "start" : "";
}
