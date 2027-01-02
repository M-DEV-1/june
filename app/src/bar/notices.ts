/** June speaking first: one notice is up at a time, and the others wait. */

import { closeNotice, nameOf } from "../shared/notice";
import type { Notice } from "../shared/wire";
import { send, tellOf } from "./june";
import { busy } from "./shown";
import { h, NOTICE, type Run } from "./store";

export const msLeft = (n: Notice) => (n.expires ? Math.max(0, Date.parse(n.expires) - Date.now()) : Infinity);

/** One that asks for an answer in time is shown at once and nothing takes its place; another waits while the owner is at the bar. */
export const noticed = (n: Notice): Run => (dispatch, get) => {
  const s = get();
  const up = s.view.notice;
  if (n.action) {
    dispatch(h.unwaited([nameOf(n)]));
    return dispatch(send({ kind: "notice", notice: n }));
  }
  // Nothing newer takes the place of what the pill has grown to ask.
  if (up?.expires || s.grown || (busy(s) && !n.expires)) return void dispatch(h.waits({ notice: n }));
  if (n.expires && up && !up.action) dispatch(h.waits({ notice: up, first: true }));
  dispatch(bring(n));
};
export const bring = (n: Notice): Run => (dispatch) => {
  dispatch(send({ kind: "notice", notice: n }));
  dispatch(h.unwaited([nameOf(n)]));
  dispatch(h.fronted(NOTICE));
};
/** Shows the next notice that waited, a question in time first. */
export const catchUp = (): Run => (dispatch, get) => {
  const { waiting, view } = get();
  if (view.notice) return;
  const left = waiting.filter((n) => msLeft(n) > 0);
  const n = left.find((x) => x.expires) ?? left[0];
  if (n) dispatch(bring(n));
  if (left.length < waiting.length) dispatch(h.unwaited(waiting.filter((x) => msLeft(x) === 0).map(nameOf)));
};
export const dropNotice = (n: Notice): Run => (dispatch) => {
  closeNotice(n);
  dispatch(send({ kind: "noticeGone" }));
  dispatch(h.fronted(undefined));
};
export const pressNotice = (n: Notice, act: string): Run => (dispatch) => {
  dispatch(h.troubled(undefined));
  if (act === "dismiss") {
    void tellOf(n, "dismissed");
    dispatch(dropNotice(n));
    return dispatch(catchUp());
  }
  if (act !== "open" && act !== "default") return dispatch(send({ kind: "noticeAct", act }));
  void tellOf(n, act === "open" && n.kind === "card" ? act : "opened");
  closeNotice(n);
  dispatch(send({ kind: "noticeAct", act }));
};
/** The main window closed a notice, so it goes here too. */
export const closedElsewhere = (closed: (n: Notice) => boolean): Run => (dispatch, get) => {
  const { waiting, view } = get();
  dispatch(h.unwaited(waiting.filter(closed).map(nameOf)));
  if (view.notice && closed(view.notice)) dispatch(send({ kind: "noticeGone" }));
};

/** The conversation is done with: what waits comes back. */
export const doneTalking = (): Run => (dispatch) => {
  dispatch(h.talked());
  dispatch(catchUp());
};
