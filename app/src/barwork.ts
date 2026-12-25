/** What the bar knows about work: the coding jobs under way and the newest question, built from the daemon's "work" and "code" events and GET /work. */

/** One queued, running or finished coding job. `moves` counts its progress events, which is all that is known about how it is going. */
export interface Job {
  id: string;
  state: "queued" | "running" | "done";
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
export interface WorkRow {
  id: string;
  state: string;
  source: string;
}

const JOB_PREFIX = "job:";
const CLOSED_KEY = "june-bar-closed";
/** How many closed questions are remembered. */
const CLOSED_KEPT = 50;

const under = (j: Job) => j.state !== "done";

/** The jobs after one "code" event. Finished jobs stay until nothing is queued or running, and one that is stuck, stopped or failed drops out. */
export function jobMoved(jobs: Job[], event: { id: string; state: string }): Job[] {
  const old = jobs.find((j) => j.id === event.id);
  let next: Job | undefined;
  if (event.state === "queued" || event.state === "running") next = { id: event.id, state: event.state, moves: (old?.moves ?? 0) + 1 };
  else if (event.state === "done" && old) next = { ...old, state: "done" };
  const after = old ? jobs.flatMap((j) => (j !== old ? [j] : next ? [next] : [])) : next ? [...jobs, next] : jobs;
  return after.some(under) ? after : [];
}

/** The queued and running jobs on the work list, for a bar that has only just started listening. */
export function jobsOn(rows: WorkRow[]): Job[] {
  return rows
    .filter((r) => r.source === "job" && (r.state === "in_progress" || r.state === "not_started"))
    .map((r) => ({ id: r.id.replace(JOB_PREFIX, ""), state: r.state === "in_progress" ? "running" : "queued", moves: 0 }));
}

/** The id the job routes know the asking job by. */
export const jobOf = (ask: Ask) => ask.id.replace(JOB_PREFIX, "");

const keyOf = (ask: Ask) => `${ask.id} ${ask.question}`;

function closedKeys(): string[] {
  try {
    return JSON.parse(localStorage.getItem(CLOSED_KEY) ?? "[]") as string[];
  } catch {
    return [];
  }
}

export const isClosed = (ask: Ask) => closedKeys().includes(keyOf(ask));

/** Remembers that the owner has closed or answered this question, across restarts. */
export function close(ask: Ask): void {
  try {
    localStorage.setItem(CLOSED_KEY, JSON.stringify([...closedKeys(), keyOf(ask)].slice(-CLOSED_KEPT)));
  } catch {
    /* storage blocked */
  }
}
