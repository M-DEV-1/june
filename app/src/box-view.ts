/** How the box looks. Given what to say, it returns the markup that styles.css draws. */

import type { Box, Talk } from "./box";
import { esc, markdown } from "./markdown";

/** The owner's question, then what June is doing or her answer, with a failed question as one sentence and a way to ask it again. */
function talkHtml({ q, doing, a, failed, sources, job }: Talk): string {
  const ctl = job ? `<div class="acts"><button type="button" data-job="stop">Stop</button><button type="button" data-job="pause">${job.paused ? "Resume" : "Pause"}</button></div>` : "";
  const ask = job?.question ? `<p class="ans" dir="auto">${esc(job.question)}</p>` : "";
  const body = failed
    ? `<p class="quiet" dir="auto">June could not answer that. ${esc(a)}</p><div class="acts"><button type="button" class="yes" data-retry>Try again</button></div>`
    : a
      ? `<div class="ans" dir="auto">${markdown(a)}</div>${sources.length ? `<small dir="auto">From ${esc(sources.join(", "))}</small>` : ""}`
      : `<p class="quiet doing" dir="auto">${esc(doing)}</p>`;
  return `<div class="head"><canvas aria-hidden="true"></canvas><h2 dir="auto">${esc(q)}</h2></div>${body}${ask}${ctl}`;
}

export function boxHtml({ lead, question, offer, quiet, answers, recording, talk, waiting }: Box): string {
  const button = (data: string, label: string) => `<button type="button" ${data}>${esc(label)}</button>`;
  const replies = question?.replies.map((r) => button(`class="na ${r.look}" data-act="${esc(r.key)}"`, r.label)).join("") ?? "";
  const need = question ? `<div class="need" data-need="${esc(question.need?.id ?? question.text)}"><p dir="auto">${esc(question.text)}</p><small dir="auto">${esc(question.where)}</small>${question.draft ? `<textarea dir="auto" rows="1" aria-label="The reply">${esc(question.draft)}</textarea>` : ""}<div class="acts">${replies}</div></div>` : "";
  const make = offer ? `<div class="acts">${button(`class="yes" data-offer`, offer.label)}</div><small dir="auto">${esc(offer.goal)}</small>` : "";
  const stop = recording ? `<div class="acts">${button("data-stop", "Stop recording")}</div>` : "";
  const hint = talk?.job?.question || answers ? "Your answer" : talk ? "Ask a follow-up" : "Ask or tell June";
  const field = `<form><input dir="auto" aria-label="${hint}" placeholder="${hint}" autocomplete="off" /></form>`;
  if (talk) return `${talkHtml(talk)}${field}<button type="button" class="more" data-back>${esc(waiting ? `Done · ${waiting}` : "Done")}</button>`;
  return `<div class="head"><canvas aria-hidden="true"></canvas>${lead ? `<h1 dir="auto">${esc(lead)}</h1>` : ""}</div>${need}${quiet ? `<p class="quiet">${esc(quiet)}</p>` : ""}${make}${stop}${field}<button type="button" class="more">See everything</button>`;
}

/** Makes the draft's field as tall as its text; styles.css stops it at six lines. */
export function fitDraft(box: HTMLElement): void {
  const draft = box.querySelector("textarea");
  if (!draft) return;
  draft.style.height = "auto";
  draft.style.height = `${draft.scrollHeight + 2}px`;
}
