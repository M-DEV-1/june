/** The presses on a step in the hover box: start it, copy what it made, or finish its item. */

import { post } from "./daemon";
import { stepPress, type Stage } from "./step";

/** Does what a step's button says. Input: the button's word ("go", "copy" or "done"), the item, and the stage shown. Output: false when the daemon did not take it, so the box can say so. */
export async function boxStep(act: string, item: string, stage: Stage): Promise<boolean> {
  if (act === "go") return stepPress(item, stage.at === "ready" ? "" : stage.label, (path, body) => post(path, body).then((r) => r?.status ?? 0));
  if (act === "copy" && stage.at === "ready") return navigator.clipboard.writeText(stage.ready.text).then(() => true, () => false);
  if (act === "done") return (await post(`/work/${encodeURIComponent(item)}/mark`, { mark: "done" }))?.ok === true;
  return false;
}
