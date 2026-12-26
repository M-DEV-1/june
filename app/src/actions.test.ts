import { expect, test, vi } from "vitest";

import { CANNOT_REACH, HOLD_MS, actionsFor, approve, approving, hold, replyOf, say, type Posted, type Review, verdictOf } from "./actions";
import { boxModel, boxText } from "./box";
import { boxHtml } from "./box-view";

const review = (verdict: string): Review => ({ id: 4, number: 7, url: "https://example.test/pull/7", author: "ines", verdict: { verdict, why: "the retry can run twice", must_fix: [1, 2, 3, 4].map((n) => ({ breaks: `Point ${n}`, where: `file${n}.go`, fix: `Fix ${n}` })), note: "Two workers can pick up one job." } });
const session = { id: "session:a", source: "session", question: "Merge it?", resume: "claude --resume a", dir: "/code/a" };
const labels = (item: Parameters<typeof actionsFor>[0], replies?: string[]) => actionsFor(item, replies).actions.map((a) => [a.label, a.look]);

/** A stand-in for a surface's POST that notes what was sent and answers as told. */
const posting = (answer: Posted) => {
  const sent: unknown[] = [];
  return { sent, post: async (path: string, body?: object) => (sent.push([path, body]), answer) };
};

test("each kind of item has the presses that finish it, the same for the box and the page", () => {
  expect(labels({ id: "review:4", source: "review", review: review("ready") })).toEqual([["Approve #7", "yes"], ["Not now", "later"], ["Open pull request", "later"]]);
  // An approval the daemon refused is not offered again as the review stands.
  expect(labels({ id: "review:4", source: "review", review: review("ready"), refused: true }).map(([l]) => l)).toEqual(["Copy note", "Not now", "Open pull request"]);
  expect(labels({ id: "review:4", source: "review", review: review("not_ready") })).toEqual([["Copy note", "yes"], ["Not now", "later"], ["Open pull request", "later"]]);
  expect(actionsFor({ id: "review:4", review: review("unfinished") }).note).toBe("Two workers can pick up one job.");
  // Without a note there is nothing to copy, and the pull request is the thing to open.
  const bare = review("not_ready");
  expect(labels({ id: "review:4", review: { ...bare, verdict: { ...bare.verdict, note: " " } } })).toEqual([["Not now", "later"], ["Open pull request", "later"]]);
  // June is told what the owner sees of a review: its points and its note by name.
  const shown = boxText(boxModel({ needs: [{ id: "review:4", source: "review", review: bare, line: "Retry change", about: "", title: "", question: "", dir: "", asks: false }], page: { lead: "", parts: [{ item: "review:4", tier: "now", text: "Retry change" }] }, running: 0 }));
  expect(shown).toContain("Must fix: Point 1; Point 2; Point 3");
  expect(shown).toContain("Note: Two workers can pick up one job.");
  expect(labels({ ...session, say: true }, ["Yes, merge", "Not yet"])).toEqual([["Yes, merge", "yes"], ["Not yet", ""], ["Not now", "later"], ["Open it", "later"]]);
  expect(actionsFor({ ...session, say: true }).answers).toBe(true);
  // What a session was refused is allowed by its own button, with no suggested answer beside it, and the field still takes other words.
  expect(labels({ ...session, say: true, allow: true }, ["Yes"])).toEqual([["Allow", "yes"], ["Not now", "later"], ["Open it", "later"]]);
  expect(actionsFor({ ...session, say: true, allow: true }).answers).toBe(true);
  expect(labels({ ...session, say: false, allow: true })).toEqual([["Not now", "later"], ["Open it", "later"]]);
  // A session that no longer takes an answer shows none as pressable, whatever June suggested, and its field is not the answer.
  expect(labels({ ...session, say: false }, ["Yes, merge", "Not yet"])).toEqual([["Not now", "later"], ["Open it", "later"]]);
  expect(actionsFor({ ...session, say: false }, ["Yes, merge"]).answers).toBe(false);
  const needs = [{ ...session, line: "Merge the tide fix", about: "", title: "", asks: false, say: false }];
  const box = boxModel({ needs, page: { lead: "", parts: [{ item: "session:a", tier: "now", text: "Merge the tide fix", replies: ["Yes, merge"] }] }, running: 0 });
  expect([box.answers, box.question?.replies.map((r) => r.label)]).toEqual([false, ["Not now", "Open it"]]);
  expect(boxHtml(box)).toContain(`<p class="about" dir="auto">${CANNOT_REACH}</p>`);
  // June cannot open a session without the command or the folder, and one that is not waiting takes no suggested answer.
  expect(labels({ ...session, resume: "" })).toEqual([["Not now", "later"]]);
  expect(labels({ ...session, dir: "" })).toEqual([["Not now", "later"]]);
  expect(labels({ ...session, say: true, state: "in_progress" }, ["Yes"])).toEqual([["Not now", "later"], ["Open it", "later"]]);
  // A job's question takes typed words with choices or without.
  expect(actionsFor({ id: "job:a", source: "job", asks: true }, ["Yes"]).answers).toBe(true);
  expect(replyOf(actionsFor({ ...session, say: true }, ["open"]).actions[0].key)).toBe("open");
});

test("a review's verdict comes first in plain words, then at most three points, with the rest for a fold", () => {
  expect(verdictOf(review("ready")).says).toBe("Ready to approve: the retry can run twice");
  const { says, points, rest } = verdictOf(review("not_ready"));
  expect([says, points]).toEqual(["Not ready to approve: the retry can run twice", ["Point 1", "Point 2", "Point 3"]]);
  expect(rest.split("\n")).toEqual(["file1.go. Fix 1", "file2.go. Fix 2", "file3.go. Fix 3", "Point 4"]);
});

test("an approval goes to the review's route, and says what happened when it did not go through", async () => {
  const ok = posting({ status: 204, text: "" });
  expect(await approve(review("ready"), ok.post)).toEqual({ done: true, says: "Approved #7" });
  expect(ok.sent).toEqual([["/reviews/4/approve", undefined]]);
  expect(await approve(review("ready"), posting({ status: 409, text: "The pull request has new commits since the review.\n" }).post)).toEqual({ done: false, refused: true, says: "The pull request has new commits since the review." });
  expect(await approve(review("ready"), posting({ status: 404, text: "" }).post)).toEqual({ done: false, refused: false, says: "That review is no longer there." });
  // No answer or a failure on the way leaves it open whether it went through, and the owner is told to look.
  for (const status of [0, 500]) expect(await approve(review("ready"), posting({ status, text: "boom" }).post)).toEqual({ done: false, says: "June cannot tell whether it was approved. Look at the pull request." });
  expect(await approve(review("ready"), posting({ status: 400, text: "" }).post)).toEqual({ done: false, refused: false, says: "It did not work, so nothing was approved." });
});

test("an answer goes into the session with the question shown, comes back when nothing was sent, and is not offered again when that is unknown", async () => {
  const ok = posting({ status: 204, text: "" });
  expect(await say(session, "Yes, merge", ok.post)).toEqual({ done: true, says: "Sent: Yes, merge", back: false });
  expect(ok.sent).toEqual([["/work/session%3Aa/say", { text: "Yes, merge", question: "Merge it?" }]]);
  expect(await say(session, "Yes", posting({ status: 409, text: "The session has moved on, so nothing was sent." }).post)).toEqual({ done: false, says: "The session has moved on, so nothing was sent.", back: true });
  expect(await say(session, "Yes", posting({ status: 500, text: "" }).post)).toEqual({ done: false, says: "Look at the session before you send it again.", back: false });
  expect(await say(session, "Yes", posting({ status: 400, text: "" }).post)).toEqual({ done: false, says: "Nothing was sent.", back: true });
});

test("what is held goes once after the wait, not at all when it is taken back, and a second press does not hold it twice", () => {
  vi.useFakeTimers();
  try {
    let went = 0;
    const undo = hold("review:1", () => went++);
    expect(undo).toBeTypeOf("function");
    expect(hold("review:1", () => went++)).toBeUndefined();
    vi.advanceTimersByTime(HOLD_MS - 1);
    expect(went).toBe(0);
    undo!();
    vi.advanceTimersByTime(HOLD_MS * 2);
    expect(went).toBe(0);
    // Once it has gone or been taken back, the same thing can be held again.
    hold("review:1", () => went++);
    hold("review:1", () => went++);
    vi.advanceTimersByTime(HOLD_MS);
    expect(went).toBe(1);
    expect(approving({ id: 1, number: 7, url: "", verdict: { verdict: "ready", why: "" } })).toBe("Approving #7");
  } finally {
    vi.useRealTimers();
  }
});

test("no card's filled button opens another app, and opening is never the first thing offered", () => {
  const notes = ["", "Please lock the row."];
  const reviews = ["ready", "not_ready", "unfinished"].flatMap((v) => notes.map((note) => ({ ...review(v), verdict: { ...review(v).verdict, note } })));
  const items = [undefined, "session", "job", "draft", "review", "task"].flatMap((source) => [undefined, ...reviews].flatMap((r) => [false, true].flatMap((flag) => [false, true].map((refused) => ({ id: "x:1", source, review: r, say: flag, asks: flag, refused })))));
  for (const item of items)
    for (const replies of [[], ["Yes"]]) {
      const opens = actionsFor(item, replies).actions.flatMap((a, at) => (a.key === "open" || a.key === "link" ? [{ at, look: a.look }] : []));
      for (const o of opens) expect([o.at > 0, o.look]).toEqual([true, "later"]);
    }
});
