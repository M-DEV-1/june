/** What the bar shows, worked out from the store: what waits, what is in front, and the one line while it is closed. */

import { createSelector } from "@reduxjs/toolkit";

import * as barwork from "../barwork";
import { boxModel, type Box } from "../box";
import type { JuneState } from "../shared/faces";
import { noticeActionLine, stepLabel } from "../state";
import { stepStage } from "../step";
import { answered, headOf, lastTurn, NOTICE, type Hover } from "./store";

/** The bar holds something of the owner's own, which stays until they end it. */
export const mine = (s: Hover) => s.talking || onAir(s);
/** A talk or a dictation has the line. */
export const onAir = (s: Hover) => s.calling > 0 || !!s.view.voice || !!s.view.dictating;
export const selectAway = (s: Hover) => !!s.call && s.announced && !s.summoned && !s.sending && !s.going.length && !onAir(s);

/** What needs the owner, in the daemon's order, without what they have just dealt with. */
export const selectNeeds = createSelector([(s: Hover) => s.items, (s: Hover) => s.page, (s: Hover) => s.out, (s: Hover) => s.refusals, (s: Hover) => s.kept], (items, page, out, refusals, kept) => {
  const listed = barwork.needs(items, page).filter((n) => !out.includes(n.id)).map((n) => (n.review && refusals[n.id] === headOf(n) ? { ...n, refused: true } : n));
  return kept && !listed.some((n) => n.id === kept.id) ? [kept, ...listed] : listed;
});
/** Every thing that waits, the notice first. Its length and `waiting` are the one count. */
export const selectQueue = createSelector([selectNeeds, (s: Hover) => !!s.view.notice], (needs, notice) => [...(notice ? [NOTICE] : []), ...needs.map((n) => n.id)]);
/** The steps on the page that something can be done about. */
const selectSteps = createSelector([(s: Hover) => s.page], (page) => (page?.parts ?? []).filter((p) => stepStage(p)).map((p) => p.item));
/** What is in front: what was there while it still waits, else the first thing that does, else the first step June offers. */
export const frontOf = createSelector([selectQueue, selectSteps, (s: Hover) => s.front], (queue, steps, front) => (front !== undefined && (queue.includes(front) || steps.includes(front)) ? front : (queue[0] ?? steps[0])));

/** The card under the line, worked out by the rules the main page has too. */
export const selectCard = createSelector([(s: Hover) => s.front, selectNeeds, (s: Hover) => s.view.notice, (s: Hover) => s.page], (front, needs, notice, page): Box | undefined => {
  if (front === undefined) return undefined;
  if (front === NOTICE) return boxModel({ notice, pressed: notice && noticeActionLine(notice, new Date()), needs: [] });
  const need = needs.find((n) => n.id === front);
  return need ? boxModel({ needs: [need], page }) : boxModel({ needs: [], page: page && { ...page, parts: page.parts?.filter((p) => p.item === front) ?? null } });
});
/** Where the front one stands in the row of what waits, 0 for a step that waits for nobody, and how many wait. */
export const selectPlace = createSelector([selectQueue, (s: Hover) => s.front, (s: Hover) => s.waiting.length], (queue, front, held) => ({ at: queue.indexOf(front ?? "") + 1, of: queue.length + held }));

/** Whether the owner is at the bar with something, so that news waits. */
export const busy = (s: Hover) => s.open && (mine(s) || s.over || s.view.input !== "" || s.kept !== undefined);

/** The bar while it is closed: one line. */
export interface Line {
  id: "sending" | "trouble" | "told" | "voice" | "down" | "thinking" | "notice" | "record" | "ended" | "waits" | "answer" | "acting" | "jobs" | "rest";
  face: JuneState;
  words: string;
  mute: boolean;
  lamp: "" | "a" | "r";
  more: number;
}

/** The lines on which the pointer resting opens what waits. */
export const OPENS = ["trouble", "notice", "waits", "answer"];

/** What the closed bar says, the most pressing first. A job and a question never hide a call or a voice session. */
export function selectLine(s: Hover): Line {
  const line = (id: Line["id"], face: JuneState, words = "", over: Partial<Line> = {}): Line => ({ id, face, words, mute: false, lamp: "", more: 0, ...over });
  const turn = lastTurn(s);
  const doing = turn?.steps?.filter((x) => !x.error).slice(-1)[0];
  const now = doing ? stepLabel(doing.name, doing.detail) : (turn?.q ?? "");
  const needs = selectNeeds(s);
  if (onAir(s)) return line("voice", "listening");
  const going = s.sending ?? s.going[0];
  if (going) return line("sending", "thinking", going.says);
  if (s.trouble) return line("trouble", "refused", s.trouble.says, { lamp: "a" });
  if (s.told) return line("told", "done", s.told);
  if (s.up === false) return line("down", "asleep", "June stopped.", { mute: true });
  if (s.view.state === "asking") return line("thinking", "thinking", now, { more: s.next.length });
  if (s.view.notice) return line("notice", "noticed", noticeActionLine(s.view.notice, new Date()) ?? s.view.notice.title, { lamp: "a", more: selectPlace(s).of - 1 });
  if (s.call) return line("record", "recording", s.call.name ? `Recording ${s.call.name}` : "Recording a call", { lamp: "r" });
  // What the owner has just asked for comes before everything that was here already.
  if (answered(s)) return line("answer", "speaking", turn?.failed ? "June could not answer." : "June has your answer.");
  const unsent = s.unsent[s.unsent.length - 1];
  if (unsent) return line("trouble", "refused", unsent.says, { lamp: "a" });
  if (s.ended) return s.ended.failed ? line("ended", "refused", `Stopped: ${s.ended.title}`, { lamp: "a" }) : line("ended", "done", `Finished: ${s.ended.title}`);
  if (needs.length) return line("waits", "noticed", needs[0].line, { lamp: "a", more: selectPlace(s).of - 1 });
  if (s.talking && turn?.job) return line("acting", "thinking", now);
  const running = s.jobs.filter((j) => j.state === "running");
  if (s.jobs.length) return line("jobs", "watching", s.peek ? [running[0]?.title ?? s.jobs[0].title, running.length > 1 && `${running.length - 1} more running`].filter(Boolean).join(" · ") : "", { mute: true });
  const news = barwork.toRead(s.items, s.page, s.seenAt);
  return line("rest", news ? "noticed" : "watching", s.peek ? (news ? "Something new to read" : "Nothing needs you") : "", { mute: true });
}
