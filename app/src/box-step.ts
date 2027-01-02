/** The presses on a step in the hover box: start it, copy what it made, finish its item, or put it off. */

import type { Posted } from "./actions";
import { post } from "./daemon";
import { stepPress, type Stage } from "./step";

/** The bar's post for the shared send functions: the status and the answer's text, or status 0 when nothing answered. */
export const posted = (path: string, body?: object): Promise<Posted> => post(path, body).then(async (r) => ({ status: r?.status ?? 0, text: (await r?.text().catch(() => "")) ?? "" }));

const NOT_DONE = "June could not do that.";

/** Does what a step's button says. Input: the button's word ("go", "copy", "done" or "later"), the item, and the stage shown. Output: "" when it was done, otherwise the sentence that says why not. */
export async function boxStep(act: string, item: string, stage: Stage): Promise<string> {
  if (act === "go") return stepPress(item, stage.at === "ready" ? "" : stage.label, posted);
  if (act === "copy" && stage.at === "ready") return navigator.clipboard.writeText(stage.ready.text).then(() => "", () => "Could not copy it.");
  if (act === "done" || act === "later") return (await post(`/work/${encodeURIComponent(item)}/mark`, { mark: act === "done" ? "done" : "hidden" }))?.ok ? "" : NOT_DONE;
  return NOT_DONE;
}
