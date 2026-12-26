/** How the box looks. Given what to say, it returns the markup that styles.css draws. */

import { CANNOT_REACH } from "./actions";
import { stageLacks, TELL } from "./step";
import { AT_WORK, type Stage } from "./step";
import type { Box, Talk, Voice } from "./box";
import { esc, markdown } from "./markdown";

/** Source text with its bold and marked words kept. */
const rich = (s: string) => esc(s).replace(/&lt;(\/?)(b|mark)&gt;/g, "<$1$2>");

/** A line that opens to show more, with the browser's own fold. */
const fold = (line: string, inside: string) => `<details><summary dir="auto">${esc(line)}</summary>${inside}</details>`;

/** The owner's question, then what June is doing or her answer, with a failed question as one sentence and a way to ask it again. */
function talkHtml({ q, doing, a, failed, direct, detail, sources, spend, job }: Talk): string {
  const ctl = job ? `<div class="acts"><button type="button" data-job="stop">Stop</button><button type="button" data-job="pause">${job.paused ? "Resume" : "Pause"}</button></div>` : "";
  const ask = job?.question ? `<p class="ans" dir="auto">${esc(job.question)}</p>` : "";
  const read = sources.length ? fold(`From ${[...new Set(sources.map((s) => s.title))].join(", ")}`, sources.map((s) => `<p dir="auto"><b>${esc(s.title)}</b> ${esc(s.meta)}<br>${rich(s.body)}</p>`).join("")) : "";
  const body = failed
    ? `<p class="ans" dir="auto">June could not answer that.</p><p class="quiet why" dir="auto">${esc(a)}</p>${detail ? fold("The whole message", `<p dir="auto">${esc(detail)}</p>`) : ""}<div class="acts"><button type="button" class="yes" data-retry>Try again</button>${direct ? `<button type="button" data-direct>Send as the answer</button>` : ""}</div>`
    : a
      ? `<div class="ans" dir="auto">${markdown(a)}</div>${read}${spend ? `<small>${esc(spend)}</small>` : ""}`
      : `<p class="quiet doing" dir="auto">${esc(doing)}</p>`;
  return `<div class="head"><canvas aria-hidden="true"></canvas><h2 dir="auto">${esc(q)}</h2></div>${body}${ask}${ctl}`;
}

/** The live voice session: the wave is the picture, with the state, the words heard and said, and one way to stop. */
function voiceHtml({ state, speaking, you, june }: Voice): string {
  return `<div class="voice"><canvas data-dots="${speaking ? "speak" : "listen"}" aria-hidden="true"></canvas><small>${esc(state)}</small>${you ? `<p class="you" dir="auto">${esc(you)}</p>` : ""}${june ? `<p dir="auto">${esc(june)}</p>` : ""}<div class="acts"><button type="button" data-hush>Stop</button></div></div>`;
}

/** A step as the box draws it: its filled button, then June's dots with its words, then what it made with Copy and Done, or one sentence and a way to try again. */
function stepHtml(stage: Stage, button: (data: string, label: string) => string): string {
  const later = button(`class="later" data-step="later"`, "Not now");
  if (stage.at === "ready") {
    const { note, text } = stage.ready;
    return `${note ? `<p class="about" dir="auto">${esc(note)}</p>` : ""}${text ? `<blockquote class="made" dir="auto">${esc(text)}</blockquote>` : ""}<div class="acts">${text ? button(`class="yes" data-step="copy"`, "Copy") : ""}${text ? button(`data-step="done"`, "Done") : ""}${later}</div>`;
  }
  if (stage.at === "failed") return `<p class="about" role="alert" dir="auto">${esc(stage.says)}</p><div class="acts">${button(`data-step="go"`, "Try again")}${later}</div>`;
  if (stage.at === "running") return `<p class="about step-runs" role="status">${esc(stage.label || AT_WORK)}</p>`;
  return `<div class="acts">${button(`class="yes" data-step="go"`, stage.label)}${later}</div>${stage.goal ? `<small dir="auto">${esc(stage.goal)}</small>` : ""}`;
}

/** The running jobs by name, each with what it does now and its own Stop. They stand under what is in front, so one that ends moves no button above it. */
export const jobsHtml = (jobs: Box["jobs"] = []): string => jobs.map((j) => `<div class="job"><p dir="auto">${esc(j.title)}${j.doing ? `<small dir="auto">${esc(j.doing)}</small>` : ""}</p><button type="button" data-halt="${esc(j.id)}" aria-label="Stop ${esc(j.title)}">Stop</button></div>`).join("");

export function boxHtml({ lead, question, step, quiet, jobs, answers, recording, talk, waiting, voice, hint: says, canTalk }: Box): string {
  if (voice) return voiceHtml(voice);
  const button = (data: string, label: string) => `<button type="button" ${data}>${esc(label)}</button>`;
  const replies = question?.replies.map((r) => button(`class="na ${r.look}" data-act="${esc(r.key)}"`, r.label)).join("") ?? "";
  // A work item's project stands beside its buttons; a notice's body is text to read, so it comes first.
  const where = question ? `<small dir="auto">${esc(question.where)}</small>` : "";
  const need = question ? `<div class="need" data-need="${esc(question.need?.id ?? question.text)}">${question.about ? `<p class="about" dir="auto">${esc(question.about)}</p>` : ""}${question.points?.length ? `<ul>${question.points.map((p) => `<li dir="auto">${esc(p)}</li>`).join("")}</ul>` : ""}${question.asked ? `<blockquote dir="auto">${esc(question.asked)}</blockquote>` : ""}${question.rest ? fold(question.points ? "Where and how to fix them" : question.need?.allow ? "All of it" : "The rest of what it asked", `<p dir="auto">${esc(question.rest)}</p>`) : ""}${question.need ? "" : where}${question.draft ? `<textarea dir="auto" rows="1" aria-label="${question.need?.review ? "The note" : "The reply"}">${esc(question.draft)}</textarea>` : ""}${question.need?.source === "session" && !question.need.say ? `<p class="about" dir="auto">${CANNOT_REACH}</p>` : ""}${replies ? `<div class="row"><div class="acts">${replies}</div>${question.need ? where : ""}</div>` : ""}</div>` : "";
  const make = step ? `<div class="need">${stepHtml(step.stage, button)}</div>` : "";
  const stop = recording ? `<div class="acts">${button("data-stop", "Stop recording")}</div>` : "";
  const hint = says || (talk?.job?.question || answers ? "Your answer" : talk ? "Ask a follow-up" : stageLacks(step?.stage) ? TELL : "Ask or tell June");
  // The whole list is one press away, at the end of the field; a conversation has its way back under it.
  const field = `<form><input dir="auto" aria-label="${hint}" placeholder="${hint}" autocomplete="off" />${canTalk ? `<button type="button" class="talk" data-voice aria-label="Talk to June" title="Talk to June (Shift+Space)"><i></i><i></i><i></i></button>` : ""}${talk ? "" : `<button type="button" class="more" aria-label="See everything" title="See everything">→</button>`}</form>`;
  if (talk) return `${talkHtml(talk)}${quiet ? `<p class="quiet" dir="auto">${esc(quiet)}</p>` : ""}${field}<div class="ends"><button type="button" class="more" data-back>${esc(waiting ? `Done · ${waiting}` : "Done")}</button>${talk.long ? `<button type="button" class="more" data-window>Continue in June</button>` : ""}</div>`;
  // The subject sits beside the dots, and a count of several is a quiet word at the end of that row.
  const title = question ? question.text : lead;
  return `<div class="head"><canvas aria-hidden="true"></canvas>${title ? `<h1 dir="auto">${esc(title)}</h1>` : ""}${question && lead ? `<small class="count">${esc(lead)}</small>` : ""}</div>${need}${make}${jobsHtml(jobs)}${quiet ? `<p class="quiet" role="status">${esc(quiet)}</p>` : ""}${stop}${field}`;
}

/** Makes the button at the end of the field say what a press does: send the typed words, or open the whole list when there are none. */
export function endOfField(box: HTMLElement): void {
  const more = box.querySelector<HTMLElement>("form .more");
  if (!more) return;
  const [sign, label] = box.querySelector("input")?.value.trim() ? ["↵", "Send"] : ["→", "See everything"];
  more.textContent = sign;
  more.title = label;
  more.setAttribute("aria-label", label);
}

/** Makes the draft's field as tall as its text; styles.css stops it at six lines. */
export function fitDraft(box: HTMLElement): void {
  const draft = box.querySelector("textarea");
  if (!draft) return;
  draft.style.height = "auto";
  draft.style.height = `${draft.scrollHeight + 2}px`;
}
