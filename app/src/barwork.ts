/** What the bar knows about work: the coding jobs under way and the newest question, built from the daemon's "work" and "code" events and GET /work. */

/** One queued, running or finished coding job. `moves` counts its progress events, which is all that is known about how it is going. */
export interface Job {
  id: string;
  state: "queued" | "running" | "done" | "stuck" | "failed";
  /** What the job is for. */
  title?: string;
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
  title?: string;
  question?: string;
  dir?: string;
  asks?: boolean;
  /** On a "draft:N" item, the whole reply June wrote. */
  draft?: string;
}

/** Something that needs the owner. `asks` means an answer can be sent from here. */
export type Need = Ask & {
  asks: boolean;
  /** "draft" is a reply to send and "chat" is whether June may look after a chat. */
  source?: string;
  draft?: string;
};

/** What needs the owner and has not been closed: questions June can be answered on first. `asked` is the newest one, which an event can name before the list has it. */
export function needs(rows: WorkRow[], asked?: Ask): Need[] {
  const waiting = rows.filter((r) => r.state === "needs_you").map((r) => ({ id: r.id, title: r.title ?? "", question: r.question || r.title || "", dir: r.dir ?? "", draft: r.draft, source: r.source, asks: r.asks ?? false }));
  const first = asked && !waiting.some((w) => w.id === asked.id) ? [{ ...asked, asks: true }] : [];
  return [...first, ...waiting].filter((n) => !isClosed(n)).sort((a, b) => Number(b.asks) - Number(a.asks));
}

const JOB_PREFIX = "job:";
const CLOSED_KEY = "june-bar-closed";
/** How many closed questions are remembered. */
const CLOSED_KEPT = 50;

const under = (j: Job) => j.state === "queued" || j.state === "running";

/** The jobs after one "code" event. Done and stuck blocks stay while another job is queued or running, a failed one stays until the box has shown it, and a stopped one drops out. */
export function jobMoved(jobs: Job[], event: { id: string; state: string; goal?: string }): Job[] {
  const old = jobs.find((j) => j.id === event.id);
  let next: Job | undefined;
  if (event.state === "queued" || event.state === "running") next = { id: event.id, state: event.state, moves: (old?.moves ?? 0) + 1, title: event.goal };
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
