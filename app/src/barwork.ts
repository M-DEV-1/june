/** What the bar knows about work: the coding jobs under way and the newest question, built from the daemon's "work" and "code" events and GET /work. */

import type { Review } from "./actions";

/** One queued, running or finished coding job. `moves` counts its progress events, which is all that is known about how it is going. */
export interface Job {
  id: string;
  state: "queued" | "running" | "done" | "stuck" | "failed";
  /** What the job is for. */
  title?: string;
  /** What it does now, in the daemon's own line, when it has said. */
  doing?: string;
  moves: number;
}

/** A question one of June's jobs is waiting on, as the work list names it. */
export interface Ask {
  id: string;
  title: string;
  question: string;
  dir: string;
}

/** The part of one GET /work row the bar reads. */
/** Whether something new is there to read: a text June made on a part of the page, or a reply she prepared or a review she finished that still waits, newer than the last time the owner had the page in front of them. Input: the rows, the page and that time in milliseconds. The pill's last dot is lit for it, and goes out once the box or the main window has shown the page. Something without a time never lights it. */
export function toRead(items: WorkRow[], page: { parts?: { ready?: { at?: string } | null }[] | null } | null | undefined, seen: number): boolean {
  const news = (at?: string) => Date.parse(at ?? "") > seen;
  return (page?.parts ?? []).some((p) => p.ready && news(p.ready.at)) || items.some((i) => i.state === "needs_you" && (!!i.draft || i.source === "review") && news(i.last_at));
}

export interface WorkRow {
  id: string;
  state: string;
  source: string;
  title?: string;
  question?: string;
  dir?: string;
  asks?: boolean;
  /** On a "draft:N" item, the whole reply June wrote. */
  draft?: string;
  /** The link of its pull request. */
  pr?: string;
  /** When it last moved. */
  last_at?: string;
  /** On a session, whether an answer can be sent into it from here. */
  say?: boolean;
  /** On a session, whether it can be once the session has ended. */
  say_later?: boolean;
  /** On a session, whether its question is something it was refused, which can be allowed from here. */
  allow?: boolean;
  resume?: string;
  message?: string;
  answered?: boolean;
  /** On a "review:N" item, the finished review. */
  review?: Review | null;
}

/** Something that needs the owner. `line` is its subject in a few words and `about` what was found or done and why the owner is asked, both June's when she has written them; `asks` means a typed answer can be sent from here. */
export type Need = Ask & {
  line: string;
  about: string;
  /** The link of its pull request, when it has one. */
  pr?: string;
  asks: boolean;
  /** "draft" is a reply to send. */
  source?: string;
  draft?: string;
  say?: boolean;
  say_later?: boolean;
  allow?: boolean;
  /** On a session, the command that reopens it. */
  resume?: string;
  /** All a waiting session said in its last turn, and whether that replies to the owner's typed words. */
  message?: string;
  answered?: boolean;
  review?: Review | null;
  /** The daemon refused to approve this review as it stands. */
  refused?: boolean;
};

/** What needs the owner, in the daemon's order: every item the page names in `needs`, with June's line about it. */
export function needs(rows: WorkRow[], page?: { needs?: string[] | null; parts: { item: string; text: string; about?: string }[] | null } | null): Need[] {
  return (page?.needs ?? []).flatMap((id) => {
    const r = rows.find((row) => row.id === id);
    const part = page?.parts?.find((p) => p.item === id);
    const line = part?.text;
    return r && line ? [{ id, line, about: part.about ?? "", pr: r.pr, title: r.title ?? "", question: r.question ?? "", dir: r.dir ?? "", draft: r.draft, source: r.source, asks: r.asks ?? false, say: r.say, say_later: r.say_later, allow: r.allow, resume: r.resume, message: r.message, answered: r.answered, review: r.review }] : [];
  });
}

const JOB_PREFIX = "job:";

const under = (j: Job) => j.state === "queued" || j.state === "running";

/** A job is named by the first line of its goal, as on the work list. */
export const titleOf = (goal = ""): string => goal.trim().split("\n", 1)[0].trim();

/** The jobs after one "code" event. Done and stuck blocks stay while another job is queued or running, a failed one stays until the box has shown it, and a stopped one drops out. */
export function jobMoved(jobs: Job[], event: { id: string; state: string; goal?: string; last?: string }): Job[] {
  const old = jobs.find((j) => j.id === event.id);
  let next: Job | undefined;
  if (event.state === "queued" || event.state === "running") next = { id: event.id, state: event.state, moves: (old?.moves ?? 0) + 1, title: titleOf(event.goal), doing: event.last };
  else if ((event.state === "done" || event.state === "stuck" || event.state === "failed") && old) next = { ...old, state: event.state };
  const after = old ? jobs.flatMap((j) => (j !== old ? [j] : next ? [next] : [])) : next ? [...jobs, next] : jobs;
  // A failed block stays until it has been seen.
  return after.some((j) => under(j) || j.state === "failed") ? after : [];
}

/** The jobs left once the box has shown the failed ones. */
export function seen(jobs: Job[]): Job[] {
  const left = jobs.filter((j) => j.state !== "failed");
  return left.some(under) ? left : [];
}

/** The queued and running jobs on the work list, for a bar that has only just started listening. */
export function jobsOn(rows: WorkRow[]): Job[] {
  return rows
    .filter((r) => r.source === "job" && (r.state === "in_progress" || r.state === "not_started"))
    .map((r) => ({ id: r.id.replace(JOB_PREFIX, ""), state: r.state === "in_progress" ? "running" : "queued", moves: 0, title: r.title }));
}

/** The id the job routes know the asking job by. */
export const jobOf = (ask: Ask) => ask.id.replace(JOB_PREFIX, "");
