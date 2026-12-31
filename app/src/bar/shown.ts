/** What the bar shows, worked out from the store: what waits, what is in front, what is new, and the pill while the bar is closed. */

import { createSelector } from "@reduxjs/toolkit";

import * as barwork from "../barwork";
import { boxModel, boxSettles, type Box } from "../box";
import type { Picture } from "../pixels";
import { nameOf } from "../shared/notice";
import { noticeActionLine, stepLabel } from "../state";
import { stepStage } from "../step";
import { answered, headOf, lastTurn, NOTICE, type Asked, type Hover } from "./store";

/** The bar holds something of the owner's own, which stays until they end it. */
export const mine = (s: Hover) => s.talking || onAir(s);
/** What keeps an open bar open once the owner has turned to something else. A talk goes on in its frame, so it keeps nothing open. */
export const stays = (s: Hover) => !s.view.voice && mine(s);
/** A talk or a dictation has the bar, as its fixed frame. */
export const onAir = (s: Hover) => s.calling > 0 || !!s.view.voice || !!s.view.dictating;
/** The lines a bar that always hides keeps to itself. The rest tell what became of something the owner did, or are a notice. */
const RESTING: Line["id"][] = ["rest", "waits", "jobs", "acting", "ended", "asks"];
/** The bar is off the screen: the owner chose when, and nothing they started or asked for needs it. */
export const selectAway = (s: Hover): boolean => ((s.hides !== "never" && !!s.call && s.announced) || (s.hides === "always" && !s.open && RESTING.includes(selectLine(s).id))) && !s.summoned && !s.sending && !s.going.length && !onAir(s);

/** What needs the owner, in the daemon's order, without what they have just dealt with. */
export const selectNeeds = createSelector([(s: Hover) => s.items, (s: Hover) => s.page, (s: Hover) => s.out, (s: Hover) => s.refusals, (s: Hover) => s.kept], (items, page, out, refusals, kept) => {
  const listed = barwork.needs(items, page).filter((n) => !out.includes(n.id)).map((n) => (n.review && refusals[n.id] === headOf(n) ? { ...n, refused: true } : n));
  return kept && !listed.some((n) => n.id === kept.id) ? [kept, ...listed] : listed;
});
/** Whether what the owner was asked is still what waits there. */
export const stillWaits = (s: Hover, need: barwork.Need) => selectNeeds(s).some((n) => n.id === need.id && n.question === need.question);
/** Every thing that waits, the notice first. Its length and `waiting` are the one count. */
export const selectQueue = createSelector([selectNeeds, (s: Hover) => !!s.view.notice], (needs, notice) => [...(notice ? [NOTICE] : []), ...needs.map((n) => n.id)]);
/** The steps on the page that something can be done about. */
const selectSteps = createSelector([(s: Hover) => s.page], (page) => (page?.parts ?? []).filter((p) => stepStage(p)).map((p) => p.item));
/** What is in front: what was there while it still waits, else the first thing that does, else the first step June offers. */
export const frontOf = createSelector([selectQueue, selectSteps, (s: Hover) => s.front], (queue, steps, front) => (front !== undefined && (queue.includes(front) || steps.includes(front)) ? front : (queue[0] ?? steps[0])));

/** The card of one thing that waits, worked out by the rules the main page has too. */
function cardOf(front: string, needs: barwork.Need[], notice: Hover["view"]["notice"], page: Hover["page"]): Box {
  if (front === NOTICE) return boxModel({ notice, pressed: notice && noticeActionLine(notice, new Date()), needs: [] });
  const need = needs.find((n) => n.id === front);
  return need ? boxModel({ needs: [need], page }) : boxModel({ needs: [], page: page && { ...page, parts: page.parts?.filter((p) => p.item === front) ?? null } });
}
/** The card under the open line. */
export const selectCard = createSelector([(s: Hover) => s.front, selectNeeds, (s: Hover) => s.view.notice, (s: Hover) => s.page], (front, needs, notice, page) => (front === undefined ? undefined : cardOf(front, needs, notice, page)));
/** Where the front one stands in the row of what waits, 0 for a step that waits for nobody, and how many wait. */
export const selectPlace = createSelector([selectQueue, (s: Hover) => s.front, (s: Hover) => s.waiting.length], (queue, front, held) => ({ at: queue.indexOf(front ?? "") + 1, of: queue.length + held }));

/** Whether the owner is at the bar with something, so that news waits. */
export const busy = (s: Hover) => s.open && (mine(s) || s.over || s.view.input !== "" || s.kept !== undefined);

/* What the pill grows for. */

/** A name for each thing that waits and what it asks, so a new question of the same job is new. */
export const selectNames = createSelector([selectNeeds, (s: Hover) => s.view.notice], (needs, notice) => [...(notice ? [`${NOTICE} ${nameOf(notice)} ${notice.expires ?? ""}`] : []), ...needs.map((n) => `${n.id} ${n.question}`)]);
/** Whether a thing on the list has come up since the bar began to listen: the owner has not met it, and it is no old question that the first scan after a start finds late. A job's time is when it began, which says nothing about when it asked. */
const isNew = (name: string, row: barwork.WorkRow | undefined, met: string[], since: number) => !met.includes(name) && (row?.source === "job" || Date.parse(row?.last_at ?? "") > since);
/** What is new and can be settled from the pill, in the daemon's order after the notice, which is new until it was met. */
export const selectNews = createSelector([selectNeeds, (s: Hover) => s.view.notice, (s: Hover) => s.page, (s: Hover) => s.met, (s: Hover) => s.since, (s: Hover) => s.items, selectNames, selectQueue], (needs, notice, page, met, since, items, names, queue): Asked[] =>
  queue
    .filter((id, i) => (id === NOTICE ? !met?.includes(names[i]) : met && isNew(names[i], items.find((r) => r.id === id), met, since)))
    .map((id) => ({ id, card: cardOf(id, needs, notice, page), notice: id === NOTICE ? notice : undefined }))
    .filter(({ card }) => boxSettles(card)));
/** Whether nothing else has the pill, so it could ask something by itself. */
export const quiet = (s: Hover) => s.up === true && !s.open && !selectAway(s) && !onAir(s) && !s.call && !s.sending && !s.going.length && !s.trouble && !s.pressing && s.view.state !== "asking";
/** Whether what the pill has grown to ask still waits. */
export const stillAsks = (s: Hover, { id, notice }: Asked) => (quiet(s) || (s.pressing && !s.open)) && selectQueue(s).includes(id) && (!notice || (!!s.view.notice && !s.view.notice.action && nameOf(s.view.notice) === nameOf(notice)));

/** The pill while the bar is closed. */
export interface Line {
  id: "sending" | "trouble" | "told" | "voice" | "down" | "thinking" | "asks" | "notice" | "record" | "ended" | "waits" | "answer" | "acting" | "jobs" | "rest";
  px: Picture;
  /** The words beside the dots, and a quieter second line under them. */
  words: string;
  second: string;
  /** What a screen reader is told where the dots say it alone. */
  says: string;
}

/** What the running jobs are, in two short lines. One job is named with what it does now, and of more there is a count. */
function jobLines(jobs: barwork.Job[], waits: string): [string, string] {
  const running = jobs.filter((j) => j.state === "running");
  const over = (state: string, words: string) => jobs.some((j) => j.state === state) && `${jobs.filter((j) => j.state === state).length} ${words}`;
  if (jobs.length === 1) return [jobs[0].title || "One job", waits || jobs[0].doing || (running.length ? "Running" : "Waiting its turn")];
  const n = running.length || jobs.length;
  return [`${n} ${n === 1 ? "job" : "jobs"} ${running.length ? "running" : "waiting their turn"}`, waits || [over("done", "done"), over("failed", "failed"), over("stuck", "waiting for you") || "nothing needs you"].filter(Boolean).join(", ")];
}

/** What the closed bar says, the most pressing first. A job and a question never hide a call or a voice session. */
export function selectLine(s: Hover): Line {
  const line = (id: Line["id"], px: Picture, words = "", second = "", says = [words, second].filter(Boolean).join(". ")): Line => ({ id, px, words, second, says });
  const turn = lastTurn(s);
  const doing = turn?.steps?.filter((x) => !x.error).slice(-1)[0];
  const now = doing ? stepLabel(doing.name, doing.detail) : (turn?.q ?? "");
  const needs = selectNeeds(s);
  const { notice } = s.view;
  if (onAir(s)) return line("voice", "hear");
  const going = s.sending ?? s.going[0];
  if (going) return line("sending", s.sending ? "count" : "act", ...((going.text && going.need.title ? [`Sending to ${going.need.title}`, going.text] : [going.says, ""]) as [string, string]), going.says);
  if (s.trouble) return line("trouble", "fail", s.trouble.says);
  if (s.told) return line("told", "done", s.told);
  if (s.up === false) return line("down", "rest", "June stopped.");
  if (s.view.state === "asking") return line("thinking", "ponder", now, s.next.length ? `${s.next.length} more to answer` : "");
  if (notice?.action) return line("told", "done", noticeActionLine(notice, new Date()));
  if (s.grown) return line("asks", "ask", "", "", s.grown.card.question?.text ?? s.grown.card.lead);
  if (notice) return line("notice", "rest", "", "", notice.title);
  if (s.call) return line("record", "record", s.call.name || "Recording");
  // What the owner has just asked for comes before everything that was here already.
  if (answered(s)) return line("answer", "tell", turn?.failed ? "June could not answer." : "June has your answer.");
  const unsent = s.unsent[s.unsent.length - 1];
  if (unsent) return line("trouble", "fail", unsent.says);
  if (s.ended) return line("ended", s.ended.failed ? "fail" : "done", s.ended.failed ? "Stopped" : "Finished", s.ended.title);
  if (s.talking && turn?.job) return line("acting", "act", now);
  if (s.jobs.length) return line("jobs", "jobs", ...jobLines(s.jobs, needs[0]?.line ?? ""));
  if (needs.length) return line("waits", "rest", "", "", [needs[0].line, needs.length > 1 && `${needs.length - 1} more`].filter(Boolean).join(". "));
  return line("rest", "rest");
}
/** How many things are there for the owner, each an amber light in the thread: what waits, or else something new to read. */
export const selectWaits = (s: Hover) => selectPlace(s).of || Number(barwork.toRead(s.items, s.page, s.seenAt));
/** Whether the pointer resting on the pill opens what waits. */
export const opensOnHover = (s: Hover) => !s.grown && (selectPlace(s).of > 0 || ["trouble", "answer"].includes(selectLine(s).id));
