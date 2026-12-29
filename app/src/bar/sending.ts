/** What the owner sends: whom the typed words are for, what waits to go to a person or a job, and the buttons of a card. */

import { nanoid } from "@reduxjs/toolkit";

import { allow, allowing, approve, approving, HOLD_MS, notWaiting, say, sentTo } from "../actions";
import * as barwork from "../barwork";
import type { Need } from "../barwork";
import type { Box } from "../box";
import { boxStep, posted } from "../box-step";
import * as daemon from "../daemon";
import { stageLacks, stepTell, type Stage } from "../step";
import { askJune, close, connect, desk, open, send, sync, takeKeys } from "./june";
import { selectNeeds, stillWaits } from "./shown";
import { h, type Run, type Sending, type To, type Unsent } from "./store";

/* The line: who gets the words. */

/** What a person or a job is called on the line. */
export const called = (need: Need) => need.title || need.line;
/** Said where another question stands by now. */
const askedElse = (need: Need) => `${called(need)} is not asking that any more, so nothing was sent.`;
/** Enter. Words go to June unless "Answer in words" named somebody else, and then only while that still waits. */
export const submit = (fresh = false): Run => (dispatch, get) => {
  const s = get();
  const text = s.view.input.trim();
  if (!text) return;
  // With June not running the words stay on the line while she is looked for again.
  if (s.up === false) return void dispatch(connect());
  const { to } = s;
  if (fresh || !to) return dispatch(askJune(text, fresh));
  // The words stay on the line for whom they were typed.
  if ("need" in to && !stillWaits(s, to.need)) return void dispatch(h.troubled({ says: selectNeeds(s).some((n) => n.id === to.need.id) ? askedElse(to.need) : notWaiting(to.name) }));
  dispatch(send({ kind: "type", value: "" }));
  if ("need" in to) return dispatch(holdSend(to.need, text, "words", true));
  dispatch(h.aimed(undefined));
  void stepTell(to.step.item, to.step.ready, text, posted).then((says) => {
    dispatch(h.stepped());
    if (says) dispatch(notSent(says, text));
    void dispatch(sync());
  });
};
export const type = (value: string): Run => (dispatch, get) => {
  if (!get().keys) dispatch(h.keyed());
  if (get().view.hint) dispatch(send({ kind: "hint", text: "" }));
  dispatch(send({ kind: "type", value }));
};
/* What goes to a person or a job. */

/** Holds something for HOLD_MS on the line, where it can be taken back; one press sends once. One already held is not held any longer. */
const holdSend = (need: Need, text: string, by: Sending["by"], typed = false): Run => (dispatch, get) => {
  if (get().out.includes(need.id)) return;
  dispatch(letGo());
  if (get().sending) void dispatch(sendNow());
  const at = Date.now();
  const says = by === "approve" ? approving(need.review!) : by === "allow" ? allowing(called(need)) : sentTo(need, text, "Sending");
  dispatch(h.holding({ need, text, by, typed, says, at }));
  dispatch(close());
  // The page may go away meanwhile, and then nothing is sent.
  setTimeout(() => get().sending?.at === at && get().sending?.need.id === need.id && !get().sending?.grasped && void dispatch(sendNow()), HOLD_MS);
};

/** Takes it back: nothing went, and the bar shows it again as it was. */
export const undo = (): Run => (dispatch, get) => {
  const { sending, view } = get();
  if (!sending) return;
  dispatch(h.undone());
  if (sending.by === "draft") dispatch(h.drafted({ id: sending.need.id, text: sending.text }));
  if (sending.typed && view.input) dispatch(notSent(`Not sent to ${called(sending.need)}.`, sending.text, sending));
  else if (sending.typed) {
    dispatch(h.aimed({ name: called(sending.need), need: sending.need }));
    dispatch(send({ kind: "type", value: sending.text }));
  }
  dispatch(open(true));
  dispatch(h.fronted(sending.need.id));
};

/** A press on Undo is over, wherever it ended, and nothing of what it was on goes. */
export const letGo = (): Run => (dispatch, get) => void (get().sending?.grasped && dispatch(undo()));

/** Gives it to the daemon. Output: whether it went, the sentence to say, and whether it may be tried again as it was. */
async function deliver({ need, text, by }: Sending): Promise<{ done: boolean; says: string; back?: boolean; refused?: boolean }> {
  if (by === "approve") return approve(need.review!, posted);
  // Which session it was is said too, since its words may stand under another card.
  const named = (r: Awaited<ReturnType<typeof say>>) => (r.done ? r : { ...r, says: `${called(need)}: ${r.says}` });
  if (by === "allow") return named(await allow(need, posted));
  if (by === "draft") return (await daemon.draftPress(need.id, "send", text)) !== undefined ? { done: true, says: "" } : { done: false, says: "Could not send it. It may have changed.", back: true };
  if (need.source === "session") return named(await say(need, text, posted));
  return (await daemon.jobAnswer(barwork.jobOf(need), text, need.question)) ? { done: true, says: "" } : { done: false, says: `Could not send to ${called(need)}.`, back: true };
}

const sendNow = (): Run<Promise<void>> => async (dispatch, get) => {
  const { sending } = get();
  if (!sending) return;
  const { need } = sending;
  dispatch(h.leaves());
  const r = await deliver(sending);
  dispatch(h.arrived(need.id));
  if (r.refused) dispatch(h.refused(need));
  if (r.done) dispatch(h.settled({ id: need.id, told: r.says || sentTo(need, sending.text) }));
  await dispatch(sync());
  dispatch(h.came(need.id));
  if (r.done) return;
  // An answer to a question that is no longer asked is not offered again.
  const asked = selectNeeds(get()).find((n) => n.id === need.id);
  const stale = need.source === "job" && sending.by === "words" && !stillWaits(get(), need);
  // A reply that is off the list or reads otherwise by now may have gone, or is not what the owner saw.
  const same = sending.by !== "draft" || asked?.draft === sending.text;
  dispatch(notSent(stale ? askedElse(need) : r.says, sending.text, r.back && !stale && same ? sending : undefined));
};

/** Says why something did not go, and keeps its words. */
const notSent = (says: string, text: string, again?: Sending): Run => (dispatch) => void dispatch(text ? h.unsentCame({ id: nanoid(), says, text, again }) : h.troubled({ says, again }));

/** Sends what did not go once more, with the same words under the same question. */
export const again = ({ again: sending, id }: Partial<Unsent>): Run => (dispatch, get) => {
  if (!sending || get().out.includes(sending.need.id)) return;
  if (id) dispatch(h.putAway(id));
  dispatch(holdSend(sending.need, sending.text, sending.by, sending.typed));
};

/* The buttons of a card. Each is given what was on the screen, so an answer goes with the question the owner saw. */

export const pressNeed = (need: Need, key: string, reply: string | undefined, draft: string): Run => (dispatch) => {
  dispatch(h.troubled(undefined));
  if (reply !== undefined) return dispatch(holdSend(need, reply, "words"));
  if (key === "") return dispatch(notNow(need));
  if (key === "approve" || key === "allow") return dispatch(holdSend(need, "", key));
  if (key === "send") return void dispatch(sendDraft(need, draft));
  if (key === "copy") return void dispatch(copy(need.id, draft));
  if (key === "open") return void dispatch(openSession(need));
  if (key === "link") void daemon.post("/open", { url: need.review?.url ?? need.pr ?? "" });
};
/** "Not now": off the list at once, and the daemon keeps it off for every window. */
const notNow = (need: Need): Run => (dispatch) => {
  dispatch(h.settled({ id: need.id }));
  void daemon.post(`/work/${encodeURIComponent(need.id)}/mark`, { mark: "hidden" }).then(() => dispatch(sync()));
};
/** Sends a prepared reply. Send takes the stored reply only, so a changed one is stored first, and one the daemon stored differently is shown and waits for another press. */
const sendDraft = (need: Need, text: string): Run<Promise<void>> => async (dispatch, get) => {
  const stored = text === need.draft ? text : await daemon.draftPress(need.id, "reply", text);
  // "Not now" or a further change meanwhile takes the press back.
  if (text !== need.draft && get().drafts[need.id] !== text) return dispatch(sync());
  if (stored === text) return dispatch(holdSend(need, text, "draft"));
  await dispatch(sync());
  if (stored !== undefined) dispatch(h.drafted({ id: need.id, text: stored }));
  dispatch(h.troubled({ says: stored === undefined ? "Could not send it. It may have changed." : "It goes out on one line. Read it once more, then press Send." }));
};
const copy = (id: string, text: string): Run<Promise<void>> => async (dispatch) => {
  const took = text.trim() !== "" && (await navigator.clipboard.writeText(text.trim()).then(() => true, () => false));
  dispatch(took ? h.copied(id) : h.troubled({ says: "Could not copy it." }));
};
/** Puts a session's last turns on its card, for when June could not open it. */
const showRecent = (id: string): Run<Promise<void>> => async (dispatch) => {
  const found = await daemon.workRecent(id);
  dispatch(h.recalled({ id, says: found ? `June could not open it. ${found.says}` : "June could not open it, and her background service did not answer. Try again in a moment.", turns: found?.turns ?? "" }));
};
/** Brings a session to the front, with the way back on the line. */
const openSession = (need: Need): Run<Promise<void>> => async (dispatch) => {
  dispatch(h.recalled({ id: need.id, says: "Opening it…", turns: "" }));
  const known = await desk.remember();
  const r = await daemon.post(`/work/${encodeURIComponent(need.id)}/open`);
  if (!r?.ok) return dispatch(showRecent(need.id));
  dispatch(h.recalled(undefined));
  dispatch(notNow(need));
  dispatch(h.backOffered(known));
};
export const goBack = (): Run => (dispatch) => {
  dispatch(h.backOffered(false));
  desk.back();
};
const idOf = (to: To): string => ("need" in to ? to.need.id : to.step.item);
export const answerInWords = (to: To): Run => (dispatch, get) => {
  if (!get().open) dispatch(open(true));
  dispatch(h.troubled(undefined));
  // Words begun for somebody else stay theirs.
  const { to: whose, view } = get();
  if (!whose || !view.input.trim() || idOf(whose) === idOf(to)) dispatch(h.aimed(to));
  void dispatch(takeKeys());
};
/** Whom the field would answer for the card in front, or undefined when it takes no words. */
export function answersTo(card: Box | undefined): To | undefined {
  if (card?.answers && card.question?.need) return { name: called(card.question.need), need: card.question.need };
  const stage = card?.step?.stage;
  return card?.step && stageLacks(stage) ? { name: "June", step: { item: card.step.item, ready: stage.ready } } : undefined;
}
export const pressStep = (act: string, item: string, stage: Stage): Run<Promise<void>> => async (dispatch) => {
  dispatch(h.troubled(undefined));
  const going = boxStep(act, item, stage);
  // A press shows at once.
  dispatch(h.stepped());
  const says = await going;
  dispatch(h.stepped());
  if (says) {
    dispatch(h.troubled({ says }));
    if (act === "go" && item.startsWith("session:")) await dispatch(showRecent(item));
    return;
  }
  if (act === "copy") return void dispatch(h.copied(item));
  await dispatch(sync());
};
export const stopCall = (): Run<Promise<void>> => async (dispatch) => {
  if (!(await daemon.meetingStop())) dispatch(h.troubled({ says: "Could not stop the recording." }));
};
export const stopJob = (id: string): Run => () => void daemon.jobStop(id);
export const pauseJob = (id: string, pause: boolean): Run => () => void daemon.actPauseResume(id, pause);
