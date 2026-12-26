/** How the box looks. Given what to say, it returns the markup that styles.css draws. */

import type { Box } from "./box";
import { esc } from "./markdown";

export function boxHtml({ lead, question, offer, quiet, answers, recording }: Box): string {
  const button = (data: string, label: string) => `<button type="button" ${data}>${esc(label)}</button>`;
  const replies = question?.replies.map((r) => button(`class="na ${r.look}" data-act="${esc(r.key)}"`, r.label)).join("") ?? "";
  const need = question ? `<div class="need" data-need="${esc(question.need?.id ?? question.text)}"><p dir="auto">${esc(question.text)}</p><small dir="auto">${esc(question.where)}</small>${question.draft ? `<textarea dir="auto" rows="1" aria-label="The reply">${esc(question.draft)}</textarea>` : ""}<div class="acts">${replies}</div></div>` : "";
  const make = offer ? `<div class="acts">${button(`class="yes" data-offer`, offer.label)}</div><small dir="auto">${esc(offer.goal)}</small>` : "";
  const stop = recording ? `<div class="acts">${button("data-stop", "Stop recording")}</div>` : "";
  const hint = answers ? "Your answer" : "Ask or tell June";
  return `<div class="head"><canvas aria-hidden="true"></canvas>${lead ? `<h1 dir="auto">${esc(lead)}</h1>` : ""}</div>${need}${quiet ? `<p class="quiet">${esc(quiet)}</p>` : ""}${make}${stop}<form><input dir="auto" aria-label="${hint}" placeholder="${hint}" autocomplete="off" /></form><button type="button" class="more">See everything</button>`;
}

/** Makes the draft's field as tall as its text; styles.css stops it at six lines. */
export function fitDraft(box: HTMLElement): void {
  const draft = box.querySelector("textarea");
  if (!draft) return;
  draft.style.height = "auto";
  draft.style.height = `${draft.scrollHeight + 2}px`;
}
