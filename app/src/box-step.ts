/** The presses on a step in the hover box: start it, copy what it made, finish its item, or put it off. */

import { post } from "./daemon";
import { stepPress, type Stage } from "./step";

/** Does what a step's button says. Input: the button's word ("go", "copy", "done" or "later"), the item, and the stage shown. Output: false when the daemon did not take it, so the box can say so. */
export async function boxStep(act: string, item: string, stage: Stage): Promise<boolean> {
  if (act === "go") return stepPress(item, stage.at === "ready" ? "" : stage.label, (path, body) => post(path, body).then((r) => r?.status ?? 0));
  if (act === "copy" && stage.at === "ready") return navigator.clipboard.writeText(stage.ready.text).then(() => true, () => false);
  if (act === "done" || act === "later") return (await post(`/work/${encodeURIComponent(item)}/mark`, { mark: act === "done" ? "done" : "hidden" }))?.ok === true;
  return false;
}
