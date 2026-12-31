// @vitest-environment jsdom
/** What a press shows before the daemon has answered must go back when the daemon refuses it, whichever change it was. */

import type { ThunkAction, UnknownAction } from "@reduxjs/toolkit";
import { beforeEach, expect, test, vi } from "vitest";

import { juneApi } from "./api";
import { daemonFetch, demo } from "./mock";
import { stubBrowser } from "./testing";
import { makeStore } from "./store";

const e = juneApi.endpoints;
const day = "2026-01-02";

/** A store that has read everything a press can change, and what all of it holds. */
async function read() {
  const store = makeStore();
  const reads = [e.conversations, e.tasks, e.allTasks, e.meetings, e.settings, e.brains, e.voices, e.rules, e.habits, e.routines].map((q) => store.dispatch((q.initiate as (arg?: undefined) => ReturnType<typeof e.tasks.initiate>)()));
  await Promise.all([...reads, store.dispatch(e.work.initiate(7)), store.dispatch(e.day.initiate(day))]);
  const held = () => JSON.stringify(Object.entries(store.getState().june.queries).map(([key, q]) => [key, q?.data]));
  const of = <T,>(query: { select: (arg: undefined) => (s: ReturnType<typeof store.getState>) => { data?: T[] } }) => query.select(undefined)(store.getState()).data!;
  const { data: work } = e.work.select(7)(store.getState());
  return { store, held, of, work: work! };
}

beforeEach(() => {
  stubBrowser();
  vi.stubGlobal("fetch", daemonFetch(demo));
});

type Read = Awaited<ReturnType<typeof read>>;
const own = ({ of }: Read) => of(e.tasks)[0].id;
const waiting = ({ work }: Read) => work.items.find((i) => i.state === "needs_you")!;

test.each<[string, (r: Read) => ThunkAction<any, any, unknown, UnknownAction>]>([
  ["a chat deleted", (r) => e.deleteConversation.initiate(r.of(e.conversations)[0].id)],
  ["a chat renamed", (r) => e.renameConversation.initiate({ id: r.of(e.conversations)[0].id, title: "Another name" })],
  ["a task added", () => e.createTask.initiate("Call the plumber")],
  ["a task done", (r) => e.setTaskStatus.initiate({ id: own(r), status: "done" })],
  ["a task dropped", (r) => e.setTaskStatus.initiate({ id: own(r), status: "dropped" })],
  ["a task deleted", (r) => e.deleteTask.initiate(own(r))],
  ["a task given away", (r) => e.setTaskOwner.initiate({ id: own(r), owner: "them" })],
  ["a call deleted", (r) => e.deleteMeeting.initiate(r.of(e.meetings)[0].id)],
  ["a recording tried again", (r) => e.retryRecording.initiate(r.of(e.meetings).find((m) => m.can_retry)!.recording!)],
  ["a setting", () => e.saveSettings.initiate({ allow_fallback: false })],
  ["the brain", (r) => e.pickBrain.initiate({ brain: e.brains.select()(r.store.getState()).data!.brains.find((b) => !b.default)!.id })],
  ["the voice", (r) => e.setVoice.initiate(e.voices.select()(r.store.getState()).data!.voices.find((v) => !v.current)!.name)],
  ["the voice model", (r) => e.setLiveModel.initiate(e.voices.select()(r.store.getState()).data!.models.find((m) => !m.current)!.name)],
  ["a rule forgotten", (r) => e.changeRule.initiate({ id: r.of(e.rules)[0].id, change: "forget" })],
  ["a habit forgotten", (r) => e.changeHabit.initiate({ id: r.of(e.habits)[0].id, change: "forget" })],
  ["a routine forgotten", (r) => e.deleteRoutine.initiate(r.of(e.routines)[0].id)],
  ["an item put off", (r) => e.markWork.initiate({ id: waiting(r).id, mark: "hidden" })],
  ["another person's task done", (r) => e.markWork.initiate({ id: `owed:${r.of(e.allTasks).find((t) => t.owner === "them" && !t.id.startsWith("task-"))!.id}`, mark: "done" })],
  ["an item brought back", (r) => e.markWork.initiate({ id: waiting(r).id, mark: "", back: { item: { ...waiting(r), title: "As it was" } } })],
  ["a job answered", (r) => e.answerCode.initiate({ id: r.work.items.find((i) => i.id.startsWith("job:") && i.state === "needs_you")!.id.slice(4), text: "yes", question: "" })],
  ["a job stopped", (r) => e.stopJob.initiate(r.work.items.find((i) => i.id.startsWith("job:"))!.id.slice(4))],
])("%s is shown at the press and is as before once it is refused", async (_, change) => {
  const r = await read();
  const before = r.held();
  // The daemon answers nothing from here on, so only the undo can put things right.
  vi.stubGlobal("fetch", async () => new Response("no", { status: 500 }));
  const sent = r.store.dispatch(change(r)) as unknown as Promise<{ error?: unknown }>;
  expect(r.held()).not.toBe(before);
  expect((await sent).error).toBeTruthy();
  await vi.waitFor(() => expect(r.held()).toBe(before));
});
