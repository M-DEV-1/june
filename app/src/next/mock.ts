/** The fake daemon: one fetch function that answers every route api.ts calls, out of a plain object of canned answers. It is imported by the tests in this folder through testing.tsx, and by the ?mock=1 browser mode below, so a screen and its test and a screenshot all read the same fixtures. Nothing here imports vitest or React.
 */

import type {
  Brain,
  Components,
  ConversationSummary,
  ConversationView,
  DaySummary,
  DayView,
  Feature,
  LibraryVoice,
  LiveModel,
  Meeting,
  TranscriptLine,
  MicTest,
  Notice,
  Routine,
  Rule,
  Habit,
  SettingsView,
  SetupView,
  Task,
  UpdateView,
  Usage,
  Voice,
  Day,
  PagePart,
  WorkItem,
  WorkPage,
} from "./api";
import type { DaemonEvent } from "../shared/wire";
import pages from "./mock-pages.json";
import { isoDay, workId } from "./format";

/** What the fake daemon holds. Anything left out answers as an empty list or an empty object, which is what a daemon with nothing recorded would say. */
export type Canned = {
  conversations?: ConversationSummary[];
  /** The rows of GET /work. */
  work?: WorkItem[];
  /** The page June wrote about that work, left out for a daemon with nothing to write one. */
  page?: WorkPage;
  /** The owner's day so far, as GET /work would give it. */
  day?: Day[];
  /** One entry per conversation id, the answer to GET /conversations/{id}. */
  turns?: Record<string, ConversationView>;
  tasks?: Task[];
  days?: DaySummary[];
  /** One entry per date, the answer to GET /days/{date}. */
  pages?: Record<string, DayView>;
  meetings?: Meeting[];
  /** What GET /recordings/{name}/transcript answers, by recording. */
  transcripts?: Record<string, TranscriptLine[]>;
  brains?: Brain[];
  /** Whether GET /brains starts out saying no brain is pinned and the router picks per question. */
  automatic?: boolean;
  voices?: Voice[];
  /** The Live models GET /voices reports beside the voice roster, one carrying current true. */
  models?: LiveModel[];
  /** What GET /voices/library lists; left out, the route answers 503, as a daemon with no key does. */
  voiceLibrary?: LibraryVoice[];
  settings?: Partial<SettingsView>;
  usage?: Usage;
  paused?: boolean;
  routines?: Routine[];
  /** What GET /rules starts out saying; left out, the route answers 404, as a daemon that learns nothing does. */
  rules?: Rule[];
  /** What GET /habits starts out saying; left out, the route answers 404, as an older daemon does. */
  habits?: Habit[];
  /** A job already under way when the page opens, for ?mock=1 to show a running job without a click: the conversation it is shown beside, its goal, and the steps it has taken so far. Read by installMock alone — daemonFetch answers GET /act/{id} from `jobs` regardless of this, and a test that wants a live job in the store dispatches progress.jobSent/jobAccepted/eventArrived itself, the same way it does for a live ask. */
  runningJob?: { id: string; conversationId: string; goal: string; steps: { text: string; expect?: string; outcome?: "pass" | "fail"; why?: string }[] };
  /** A notice already dealt with from its own desktop notification when the page opens, for ?mock=1 to show the line it turns into (see noticeActionMessage in format.ts and reactToNotice in store.ts) without a click. title and place are the hover window's own concern and left out here since this window never reads them. */
  notice?: Pick<Notice, "body" | "id" | "kind" | "action" | "until">;
  /** What POST /dictate/stop answers with once a recording is stopped. Defaults to a fixed sentence, same as a daemon that transcribed something. */
  dictateText?: string;
  /** What GET /setup starts out saying. Left out, setup reads as long finished, so every other fixture opens on Chats the way it always has. */
  setup?: Partial<SetupView>;
  /** What GET /components starts out saying; left out, the route answers 404, as a daemon without local features does. */
  components?: Components;
  /** What GET /update starts out saying; left out, the route answers 404. */
  update?: UpdateView;
  /** Whether POST /update fails partway, the way a download that does not match SHA256SUMS does. */
  updateFails?: boolean;
  /** What POST /setup/mic-test answers, and after how many milliseconds. */
  mic?: MicTest;
  micMs?: number;
  /** How long the fake daemon stays unreachable after anything that restarts it, in milliseconds. */
  restartMs?: number;
  /** How long the old daemon keeps answering once a restart has begun, as the real one does through its shutdown (closing a recording, flushing the last activity), in milliseconds. */
  stopMs?: number;
  /** Whether every restart fails to start its replacement, leaving the old daemon running, as a program held by antivirus does. */
  restartFails?: boolean;
  /** Whether POST /setup/complete fails to save, as a locked or unwritable june-config.json does. */
  completeFails?: boolean;
  /** Whether no newer release is known when the page opens, and the daily check finds one a few seconds later. */
  updateLater?: boolean;
  /** Whether a meeting is being recorded, which the routes that restart June refuse for, and which the browser mode's stream says the moment it opens. */
  recording?: boolean;
  /** The routes that should fail, each written "METHOD /path", so a test can see what the window says when a write does not go through. */
  fails?: string[];
  /** Whether every change is refused, so that what a press showed can be seen to go back. */
  refuses?: boolean;
  /** Whether a pressed step fails. */
  stepFails?: boolean;
};

/** One call the window made, as the fake daemon saw it. */
export type Call = { method: string; path: string; body?: unknown };

/** The settings a screen can read without the test having to fill in every field. */
const emptySettings: SettingsView = {
  data_dir: "/home/you/.june",
  store_bytes: 0,
  recordings_bytes: 0,
  models_bytes: 0,
  voice_model: "",
  brain: "",
  embed_model: "none",
  meetings_enabled: false,
  capture_enabled: true,
  keep_audio_days: -1,
  daemon_started: "",
  version: "dev",
  hotkey: "",
  claude_usage_from_login: true,
  update_check: true,
  allow_fallback: true,
  meetings_offer: "ask",
};

/** What GET /setup says when a fixture names nothing: setup long finished. */
const finishedSetup: SetupView = {
  done: true,
  version: "dev",
  gemini_key: false,
  brain_ready: true,
  default_brain: "",
  autostart: true,
  hotkey: "Ctrl+Alt+Space",
  restart_pending: false,
  data_dir: "/home/you/.june",
  key_pattern: "^[A-Za-z0-9._\\-]{20,256}$",
};

/** The file each feature's progress names while it downloads, the largest one it fetches, as the real downloader reports it. */
const FEATURE_FILE: Record<string, string> = {
  transcribe: "ggml-medium.bin",
  speakers: "wespeaker_en_voxceleb_CAM++.onnx",
  memory: "embeddinggemma-300M-Q8_0.gguf",
  summaries: "gemma-4-E2B-it-Q4_0.gguf",
};

/** How often the fake daemon sends a download's or an update's progress, and in how many steps a download completes. */
const MOCK_TICK_MS = 250;
const MOCK_TICKS = 28;

/** A fake daemon as one fetch function. Input: what it should answer with, the list to record every call in — the tests read that list to check a click wrote what it should have, and the browser mode passes one it ignores — and, for the browser mode, where to send the events a real daemon would put on its stream (a download's progress, the microphone test's level, an update's steps). Output: a function with fetch's own signature, to be put in fetch's place.
 *
 * Nothing here imports vitest, so the same fake serves the test suite and the ?mock=1 page a plain browser tab opens. Anything that restarts the real daemon — a Gemini key, finishing setup with a restart pending, POST /restart, an update — has this one announce it on the stream, keep answering for stopMs as the real one does through its shutdown, and then go unreachable for restartMs, so the window's own wait for a restart runs against it exactly as it would against the real one.
 */
export function daemonFetch(canned: Canned = {}, calls: Call[] = [], emit?: (ev: DaemonEvent) => void): typeof fetch {
  // Plays an ask out on the event stream as the daemon does: a status, then for words under an item what the card tool proposes, June's answer, and the end. The words choose which: "fail…" ends in an error, a question is answered in words, "later" or "not now" puts the item off, words under a reply reword it, and anything else under an item is proposed as its answer.
  const playAsk = (conversation_id: string, { question = "", item = "", item_question = "" }: { question?: string; item?: string; item_question?: string }) => {
    if (!emit) return;
    const say = (type: DaemonEvent["type"], text = "", detail = "") => emit({ id: "ask-1", type, text, detail, conversation_id: type === "answer" ? conversation_id : undefined });
    const propose = (what: string, text = "") => say("propose", text, JSON.stringify({ do: what, item, question: item_question }));
    const steps = [() => say("status", "Checking.")];
    if (/^fail/i.test(question)) steps.push(() => say("error", "The model did not answer."));
    else {
      if (/^list/i.test(question)) steps.push(() => say("answer", "Five of them are older than 30 days:\n\n- orders-2026-10-02, 9 GB\n- orders-2026-10-09, 9 GB\n- orders-2026-10-16, 8 GB\n- orders-2026-10-23, 8 GB"));
      else if (!item || question.endsWith("?")) steps.push(() => say("answer", "Nightly copies of the orders database, 38 of them, the oldest from October. The last good one is from Saturday."));
      else if (/\b(later|not now)\b/i.test(question)) steps.push(() => propose("later"), () => say("answer", "Put off. It comes back when it moves again."));
      else if (item.startsWith("draft:")) steps.push(() => propose("reword", "Friday at ten works better for me."), () => say("answer", "The reply now says Friday at ten."));
      else steps.push(() => propose("answer", question), () => say("answer", "Ready on the card. Press Send, or Enter again."));
      steps.push(() => say("done"));
    }
    steps.forEach((step, at) => setTimeout(step, 500 * (at + 1)));
  };
  const fails = new Set(canned.fails ?? []);
  let setupState: SetupView = { ...finishedSetup, ...(canned.setup ?? {}) };
  let brains = [...(canned.brains ?? [])];
  const components: Components | undefined = canned.components ? { ...canned.components, features: canned.components.features.map((f) => ({ ...f })) } : undefined;
  // With updateLater the daily check has not found the release yet; it does a few seconds in (see the timer below).
  let update: UpdateView | undefined = canned.update ? (canned.updateLater ? { ...canned.update, latest: "", available: false, release_url: "", can_install: false } : { ...canned.update }) : undefined;
  // A restart runs in two parts, as the real one does: the old daemon still answering through its shutdown until stoppingUntil, then nothing answering until downUntil.
  let stoppingUntil = 0;
  let downUntil = 0;
  const stopping = () => Date.now() < stoppingUntil;
  const recording = canned.recording ?? false;
  // One download at a time, the way the real downloader runs them.
  const queue: string[] = [];
  let running: { id: string; timer: ReturnType<typeof setInterval> } | undefined;
  // How far each download had got when a restart cut it off, in ticks, so it carries on from there the way the real downloader resumes a partial file.
  const partial: Record<string, number> = {};
  // A restart POST /setup/complete owed but put off while something downloads, carried out once the queue is empty.
  let restartWhenIdle = false;
  const busy = () => Boolean(running) || queue.length > 0;

  /** Restarts the fake daemon, announcing it on the stream the way announce in cmd/lifecycle.go does. Input: whether the replacement shows its window — true when a request the person made set the restart off, false for the one setup put off until a download ended — and how long nothing answers. Output: false when the restart failed (restartFails), with the daemon still running and "restart_failed" announced instead.
   * The old daemon answers for stopMs more and then goes for restartMs, and comes back as a restarted one: nothing waiting on a restart any more, and the download queue taken up again, since the real downloader keeps it in state.json and resumes it from the partial files (resume in internal/components). */
  const goDown = (reopen: boolean, ms = canned.restartMs ?? 2500): boolean => {
    if (canned.restartFails) {
      emit?.({ id: "june", type: "lifecycle", text: "restart_failed", detail: JSON.stringify({ error: "the replacement daemon could not be started: Access is denied." }), failed: true });
      return false;
    }
    emit?.({ id: "june", type: "lifecycle", text: "restarting", detail: JSON.stringify({ reopen }), failed: false });
    comeBackAfter(ms);
    return true;
  };

  /** Stops the fake daemon and brings it back as a new one, with nothing announced: what a restart does once under way, and what the installer's quit does on its own. Input: how long nothing answers. */
  const comeBackAfter = (ms: number) => {
    stoppingUntil = Date.now() + (canned.stopMs ?? 600);
    downUntil = stoppingUntil + ms;
    setupState = { ...setupState, restart_pending: false };
    restartWhenIdle = false;
    if (running) {
      clearInterval(running.timer);
      queue.unshift(running.id);
      running = undefined;
    }
    if (!components) return;
    components.restart_pending = false;
    for (const f of components.features) if (f.state === "installing") f.state = "queued";
    if (queue.length) setTimeout(runQueue, downUntil - Date.now() + 50);
  };

  /** The refusal the routes that restart June give while a restart would cut something short, as internal/ipc/setup.go words it, or undefined when nothing would. Input: what the route does, as the start of the sentence. */
  const restartRefusal = (doing: string) => {
    if (recording) return { status: 409, body: { error: "recording", message: `${doing} restarts June, which would end the meeting recording, and the rest of the call would not be recorded. Try again once the meeting is over.` } };
    if (busy()) return { status: 409, body: { error: "downloading", message: `${doing} restarts June, which would stop the local features downloading now. Try again once they finish, or cancel the download first.` } };
    return undefined;
  };

  // The daily check finding the release, which the real updater announces as an "update" event with text "available" and the version as its id (internal/update/check.go).
  if (canned.update && canned.updateLater && emit) {
    const found = canned.update;
    setTimeout(() => {
      update = { ...found };
      emit({ id: found.latest, type: "update", text: "available", detail: "", failed: false });
    }, 4000);
  }

  /** Starts the next queued download, playing its progress onto the stream as the real downloader would. Without a stream to play onto — the test suite — a queued feature simply stays queued. */
  const runQueue = () => {
    if (!components || running || !emit) return;
    const id = queue.shift();
    if (!id) {
      // Nobody asked for this restart just now, so its replacement comes up hidden, as restartWhenFree's does.
      if (restartWhenIdle) goDown(false);
      return;
    }
    const f = components.features.find((x) => x.id === id);
    if (!f) return runQueue();
    f.state = "installing";
    const send = (text: string, detail = {}) => emit({ id, type: "component", text, detail: JSON.stringify(detail), failed: false });
    let i = partial[id] ?? 0;
    const timer = setInterval(() => {
      i++;
      if (i <= MOCK_TICKS) partial[id] = i;
      const total = f.download_bytes;
      if (i <= MOCK_TICKS) send("downloading", { file: FEATURE_FILE[id] ?? id, done: Math.round((total * i) / MOCK_TICKS), total, bps: Math.round(((total / MOCK_TICKS) * 1000) / MOCK_TICK_MS) });
      else if (i === MOCK_TICKS + 3) send("verifying");
      else if (i === MOCK_TICKS + 6) send("extracting");
      else if (i === MOCK_TICKS + 9) send("testing");
      else if (i === MOCK_TICKS + 12) {
        clearInterval(timer);
        running = undefined;
        delete partial[id];
        f.state = "installed";
        if (f.needs_restart) {
          components.restart_pending = true;
          setupState = { ...setupState, restart_pending: true };
        }
        send("installed");
        runQueue();
      }
    }, MOCK_TICK_MS);
    running = { id, timer };
  };

  /** Plays an update's download, check and install onto the stream, ending in the fake daemon going away and coming back as the new version — or, with updateFails, in the failure the real updater reports for a download that does not match SHA256SUMS. */
  const runUpdate = () => {
    if (!update || !emit) return;
    const u = update;
    const total = 26_214_400;
    let i = 0;
    update = { ...u, state: "downloading", error: "" };
    const timer = setInterval(() => {
      i++;
      if (i <= 16) emit({ id: "update", type: "update", text: "downloading", detail: JSON.stringify({ done: Math.round((total * i) / 16), total }) });
      else if (i === 18) {
        if (canned.updateFails) {
          clearInterval(timer);
          update = { ...u, state: "failed", error: "the download did not match its checksum" };
          emit({ id: "update", type: "update", text: "failed", detail: "{}", failed: true });
          return;
        }
        update = { ...u, state: "ready" };
        emit({ id: "update", type: "update", text: "verifying", detail: "{}" });
      } else if (i === 21) {
        clearInterval(timer);
        emit({ id: "update", type: "update", text: "installing", detail: "{}" });
        update = { ...u, current: u.latest, available: false, state: "idle" };
        setupState = { ...setupState, version: u.latest };
        comeBackAfter(4000);
      }
    }, MOCK_TICK_MS);
  };

  /** Plays the microphone test's levels onto the stream for as long as it listens: speech-shaped when the fixture says the test heard something, a near-silent floor when it did not. */
  const playLevels = (heard: boolean, ms: number) => {
    if (!emit) return;
    let i = 0;
    const timer = setInterval(() => {
      i++;
      const mic = heard ? 0.04 + 0.4 * Math.abs(Math.sin(i / 2.3)) * Math.abs(Math.sin(i / 7.1)) : 0.003;
      emit({ id: "mic-test", type: "level", detail: JSON.stringify({ mic }) });
    }, 60);
    setTimeout(() => clearInterval(timer), ms);
  };
  // Both lists are the daemon's own copies: a delete takes a row out, a new chat puts one in, and a status change moves a task, so the next read answers what the write left behind rather than what the test first handed over.
  let conversations = [...(canned.conversations ?? [])];
  let tasks = [...(canned.tasks ?? [])];
  let routines = [...(canned.routines ?? [])];
  let rules = canned.rules?.map((r) => ({ ...r }));
  let habits = canned.habits?.map((h) => ({ ...h }));
  let nextRoutineID = routines.length + 1;
  // What a tick on either screen last set a task to, kept apart from `tasks` itself because a dropped item falls out of that list — GET /tasks would not return it either — but a day that raised it still needs to say so.
  const statusById = new Map<string, { done: boolean; status: string }>();
  // Settings the mock daemon holds in place: a POST /settings changes this, and the next GET /settings sees it, the same way the task lists above hold what a write left behind.
  let settingsState: Partial<SettingsView> = { ...(canned.settings ?? {}) };
  // Pausing and resuming change what GET /status says, the way they do on the daemon, so the pause control and the strip across the top can be seen to work.
  let paused = canned.paused ?? false;
  let pausedUntil = "";
  // Whether no brain is pinned, which POST /brains changes and GET /brains reads back.
  let automatic = canned.automatic ?? false;

  let work = [...(canned.work ?? [])];
  let meetings = canned.meetings ?? [];
  let typedTasks = 8;
  const marks = new Map<string, string>();
  const changed = () => emit?.({ id: "work", type: "work", text: "" });
  /** The items the owner has changed, which the page June wrote is no longer true about. */
  const touched = new Set<string>();
  /** When each item's step was pressed. */
  const steps = new Map<string, number>();
  /** The name June gave each goal the owner has renamed. */
  const firstNames = new Map<string, string>();
  /** The page as the daemon orders it, reduced to the states the fixtures have. */
  const pageOf = (items: WorkItem[]): WorkPage => {
    const part = (i: WorkItem): PagePart => {
      const waits = i.source === "draft" ? "Waits for your reply" : i.source === "chat" ? "Needs your yes or no" : "Waits for your answer";
      const [tier, ...why]: [PagePart["tier"], ...PagePart["why"]] = i.running ? ["mine", "june", "June is on it"] : i.state !== "needs_you" ? ["later", "later", "Yours to start"] : i.asks ? ["now", "blocks", "Stopped until you answer"] : [i.source === "draft" ? "now" : "next", "waits", waits];
      return { text: i.title, more: i.question, item: i.id, tier, why };
    };
    const stepOf = (p: PagePart): PagePart => {
      const at = steps.get(p.item);
      if (at === undefined || !p.offer) return p;
      if (Date.now() - at < STEP_MS) return { ...p, offer: null, step_state: "running" };
      if (canned.stepFails) return { ...p, step_state: "failed", step_note: "The model did not answer in time." };
      return { ...p, offer: null, ready: { label: "Note to Olu", text: "Olu, the upgrade to Node 24 is three packages away: pdfkit, sharp and node-sass. I have the versions that fix the first two and a replacement for the third. Shall I start on Thursday?", note: "I kept it to what is left and one question. It is not sent.", at: new Date().toISOString() } };
    };
    const written = (canned.page?.parts ?? []).filter((p) => !touched.has(p.item)).map(stepOf);
    const others = items.filter((i) => i.state !== "done" && !written.some((p) => p.item === i.id)).map(part);
    const all = [...written, ...others];
    const of = (t: PagePart["tier"]) => all.filter((p) => p.tier === t);
    const now = of("now").slice(0, 3);
    const next = [...of("now").slice(3), ...of("next")].map((p) => ({ ...p, tier: "next" as const }));
    const parts = [...now, ...next.slice(0, 3), ...of("mine"), ...next.slice(3).map((p) => ({ ...p, tier: "later" as const })), ...of("later")];
    const lead = canned.page && touched.size === 0 ? canned.page.lead : "";
    const { ahead, goals } = canned.page ?? {};
    const settles = (id: string) => items.some((i) => i.id === id && i.state === "needs_you" && (i.asks || i.draft || i.resume || i.review));
    return { at: canned.page?.at ?? new Date().toISOString(), lead, ahead: lead ? ahead : undefined, goals, parts, needs: canned.page?.needs?.filter((id) => !touched.has(id) && settles(id)) ?? parts.filter((p) => settles(p.item)).map((p) => p.item) };
  };
  /** Moves a job's row on, as the daemon does when a job changes. */
  const moveJob = (id: string, state: WorkItem["state"], running: boolean) => {
    work = work.map((i) => (i.id === `job:${id}` ? { ...i, state, running, question: undefined, last_at: new Date().toISOString() } : i));
    touched.add(`job:${id}`);
    changed();
  };

  const answer = (method: string, path: string, body: unknown, params: URLSearchParams): { status: number; body: unknown } => {
    const conversation = /^\/conversations\/([^/]+)$/.exec(path);
    const title = /^\/conversations\/([^/]+)\/title$/.exec(path);
    const day = /^\/days\/(.+)$/.exec(path);
    const done = /^\/tasks\/([^/]+)\/done$/.exec(path);
    const ownerPatch = /^\/tasks\/([^/]+)$/.exec(path);
    const routineRun = /^\/routines\/([^/]+)\/run$/.exec(path);
    const noticeAction = /^\/notices\/[^/]+\/[^/]+\/action$/.exec(path);
    const routineID = /^\/routines\/([^/]+)$/.exec(path);
    const ruleChange = /^\/rules\/(\d+)\/(on|off|forget)$/.exec(path);
    const habitChange = /^\/habits\/(\d+)\/(yes|no|off|forget)$/.exec(path);
    const jobPause = /^\/act\/([^/]+)\/pause$/.exec(path);
    const jobResume = /^\/act\/([^/]+)\/resume$/.exec(path);
    const mark = /^\/work\/([^/]+)\/(?:mark|open)$/.exec(path);
    const control = /^\/jobs\/([^/]+)\/(answer|stop)$/.exec(path);
    const named = /^\/work\/goals\/([^/]+)\/name$/.exec(path);
    if (method === "POST" && named && canned.page?.goals) {
      // The owner's name stands in the goal and in June's sentence; an empty one gives the first name back.
      const { name } = body as { name: string };
      const goal = canned.page.goals.find((g) => g.id === named[1]);
      if (!goal) return { status: 404, body: {} };
      const next = name || firstNames.get(goal.id) || goal.name;
      firstNames.set(goal.id, firstNames.get(goal.id) ?? goal.name);
      canned = { ...canned, page: { ...canned.page, lead: canned.page.lead.replace(goal.name, next), goals: canned.page.goals.map((g) => (g === goal ? { ...g, name: next, named_by_owner: !!name } : g)) } };
      changed();
      return { status: 200, body: {} };
    }
    if (method === "GET" && path === "/work") {
      const items = work.map((i) => (marks.get(i.id) === "hidden" ? { ...i, state: "set_aside" } : marks.get(i.id) === "done" ? { ...i, state: "done", running: false, asks: false, question: undefined } : marks.get(i.id) === "" && i.state === "set_aside" ? { ...i, state: "needs_you" } : i));
      return { status: 200, body: { items, page: pageOf(items as WorkItem[]), writing: false, day: canned.day } };
    }
    if (method === "POST" && mark) {
      const [id, to] = [decodeURIComponent(mark[1]), (body as { mark: string } | undefined)?.mark ?? "hidden"];
      // With its mark taken back an item is as it was when June wrote about it, so her words stand again.
      if (to) touched.add(id);
      else touched.delete(id);
      marks.set(id, to);
      // A task or a promise is finished or reopened in the list of tasks itself, as in work.Service.SetMark.
      if (to !== "hidden") tasks = tasks.map((t) => (workId(t) === id ? { ...t, done: to === "done" } : t));
      return { status: 204, body: null };
    }
    if (method === "POST" && path === "/code") {
      const { goal, dir } = body as { goal: string; dir: string };
      const id = `new-${work.length}`;
      work = [{ id: `job:${id}`, state: "in_progress", running: true, source: "job", title: goal, dir, last_at: new Date().toISOString() }, ...work];
      return { status: 202, body: { id } };
    }
    const drafted = /^\/drafts\/([^/]+)\/(\w+)$/.exec(path);
    if (method === "POST" && drafted) {
      const { reply } = body as { reply: string };
      const held = work.find((i) => i.id === `draft:${drafted[1]}` || i.id === `chat:${drafted[1]}`);
      if (drafted[2] === "send" && held?.draft !== reply) return { status: 409, body: null };
      touched.add(held?.id ?? "");
      work = work.flatMap((i) => (i !== held ? [i] : drafted[2] === "reply" ? [{ ...i, draft: reply }] : drafted[2] === "send" ? [{ ...i, state: "done" as const }] : []));
      return { status: 204, body: null };
    }
    if (method === "POST" && control) {
      if (control[2] === "answer") moveJob(control[1], "in_progress", true);
      else moveJob(control[1], "done", false);
      return { status: 204, body: null };
    }
    if (method === "GET" && path === "/conversations") return { status: 200, body: { conversations } };
    if (method === "GET" && conversation) return { status: 200, body: canned.turns?.[decodeURIComponent(conversation[1])] ?? { id: conversation[1], title: "", brain: "", turns: [] } };
    if (method === "POST" && path === "/conversations") {
      conversations = [{ id: "new", title: "New conversation", brain: "", last: "", updated: new Date().toISOString() }, ...conversations];
      return { status: 201, body: { id: "new" } };
    }
    if (method === "DELETE" && conversation) {
      conversations = conversations.filter((c) => c.id !== decodeURIComponent(conversation[1]));
      return { status: 204, body: null };
    }
    if (method === "POST" && title) {
      conversations = conversations.map((c) => (c.id === decodeURIComponent(title[1]) ? { ...c, title: (body as { title: string }).title } : c));
      return { status: 204, body: null };
    }
    // A pressed step runs for a moment, then stands ready with what it made, or failed under ?step=fail.
    // An approval finishes its review, and an answer sent into a session takes its question off the list.
    const approved = /^\/reviews\/(\d+)\/approve$/.exec(path);
    const said = /^\/work\/([^/]+)\/(?:say|allow)$/.exec(path);
    if (method === "POST" && (approved || said)) {
      const id = approved ? `review:${approved[1]}` : decodeURIComponent(said![1]);
      touched.add(id);
      marks.set(id, approved ? "done" : "hidden");
      return { status: 204, body: null };
    }
    if (method === "GET" && /^\/work\/[^/]+\/recent$/.test(path)) return { status: 200, body: { says: "It is open in another window.", turns: "you: Go on with it, please.\n\nsession: The first part is done. The second waits for your word." } };
    const stepped = /^\/work\/([^/]+)\/step$/.exec(path);
    if (method === "POST" && stepped) {
      const id = decodeURIComponent(stepped[1]);
      if (steps.has(id) && !canned.stepFails) return { status: 409, body: {} };
      steps.set(id, Date.now());
      setTimeout(changed, STEP_MS + 100);
      changed();
      return { status: 202, body: {} };
    }
    if (method === "POST" && path === "/ask") {
      // A question naming no conversation is what a fresh draft's first message sends; the daemon opens one of its own, exactly as POST /conversations does, and every later question in it names the id back.
      const cid = typeof body === "object" && body !== null && "conversation_id" in body ? String((body as { conversation_id: unknown }).conversation_id ?? "") : "";
      const made: ConversationSummary = { id: "new-ask", title: "New conversation", brain: "", last: "", updated: new Date().toISOString() };
      if (!cid) conversations = [made, ...conversations];
      playAsk(cid || made.id, body as { question?: string; item?: string; item_question?: string });
      return { status: 202, body: { id: "ask-1", conversation_id: cid || made.id } };
    }
    if (method === "POST" && path === "/act") return { status: 202, body: { id: "act-1" } };
    if (method === "POST" && (jobPause || jobResume)) return { status: 204, body: null };
    if (method === "GET" && path === "/tasks") {
      // Mirrors internal/ipc/tasks.go's listTasks: ?owner defaults to "me", "all" filters nothing out, anything else matches the row's own owner exactly.
      const owner = params.get("owner") || "me";
      const filtered = owner === "all" ? tasks : tasks.filter((t) => t.owner === owner);
      return { status: 200, body: { tasks: filtered } };
    }
    if (method === "POST" && path === "/tasks") {
      const id = `task-${++typedTasks}`;
      tasks = [{ id, title: (body as { title: string }).title, source: "you", owner: "me", when: new Date().toISOString(), done: false, conversation_id: "c9", detail: "you said" }, ...tasks];
      return { status: 201, body: { id, conversation_id: "c9" } };
    }
    if (method === "POST" && done) {
      const status = typeof body === "object" && body !== null && "status" in body ? String((body as { status: unknown }).status) : "";
      const id = decodeURIComponent(done[1]);
      statusById.set(id, { done: status === "done", status });
      if (status === "dropped") tasks = tasks.filter((t) => t.id !== id);
      else tasks = tasks.map((t) => (t.id === id ? { ...t, done: status === "done" } : t));
      return { status: 200, body: null };
    }
    if (method === "DELETE" && ownerPatch) {
      // Mirrors internal/ipc.taskDelete: only a task the user typed in goes, and a noticed item is refused.
      const id = decodeURIComponent(ownerPatch[1]);
      if (!id.startsWith("task-")) return { status: 400, body: null };
      tasks = tasks.filter((t) => t.id !== id);
      return { status: 204, body: null };
    }
    if (method === "PATCH" && ownerPatch) {
      // Mirrors internal/ipc.TaskOwner: writes the owner the user just picked onto that row, so the next GET /tasks reads it back the same way the daemon would.
      const owner = typeof body === "object" && body !== null && "owner" in body ? String((body as { owner: unknown }).owner) : "";
      const id = decodeURIComponent(ownerPatch[1]);
      tasks = tasks.map((t) => (t.id === id ? { ...t, owner: owner as Task["owner"] } : t));
      return { status: 200, body: null };
    }
    if (method === "GET" && path === "/days") return { status: 200, body: { days: canned.days ?? [] } };
    if (method === "GET" && day) {
      const date = decodeURIComponent(day[1]);
      const page = canned.pages?.[date] ?? { date, page: "", you: [], tasks: [], heading: "" };
      // The day's raised list and GET /tasks are two views of the same rows: a tick made on either screen is read here off the same statusById a done toggle just wrote, so a fixture only has to say what a day raised, not repeat whatever it was last ticked to.
      const raised = page.tasks.map((t) => {
        const live = statusById.get(t.id);
        return live ? { ...t, done: live.done, status: live.status } : t;
      });
      return { status: 200, body: { ...page, tasks: raised } };
    }
    if (method === "GET" && path === "/meetings") return { status: 200, body: { meetings } };
    if (method === "DELETE" && path.startsWith("/meetings/")) {
      meetings = meetings.filter((m) => m.id !== decodeURIComponent(path.split("/")[2]));
      return { status: 204, body: null };
    }
    const words = /^\/recordings\/([^/]+)\/transcript$/.exec(path);
    if (words) return { status: 200, body: { lines: canned.transcripts?.[words[1]] ?? [] } };
    if (method === "POST" && /^\/recordings\/[^/]+\/retry$/.test(path)) return { status: 202, body: null };
    if (method === "GET" && path === "/brains") return { status: 200, body: { brains, automatic } };
    // Picking "auto" hands the choice back to the router and any brain pins it again, the same way round the real route has it, so the picker's Automatic row lights and unlights against the mock too.
    if (method === "POST" && path === "/brains") {
      const { brain, default: makeDefault } = (body ?? {}) as { brain?: string; default?: boolean };
      if (brain === "auto") automatic = true;
      else if (makeDefault !== false) automatic = false;
      return { status: 200, body: { brains, automatic } };
    }
    if (method === "GET" && path === "/setup") return { status: 200, body: setupState };
    // The real route asks Google; this one reads the key itself, so every answer the window has to explain can be had by typing it: "offline" is Google out of reach, "env" a key the environment already sets, "noapi" a well-formed key Google refuses for a reason of its own, and anything else not shaped like a Gemini key one Google calls not valid. force saves whatever was typed, as the real route does. The messages are the real route's and Google's own.
    if (method === "POST" && path === "/setup/gemini-key") {
      const { key = "", force = false } = (body ?? {}) as { key?: string; force?: boolean };
      if (!force && key === "offline") return { status: 502, body: { error: "unreachable", message: "June could not reach Google to check the key: dial tcp: lookup generativelanguage.googleapis.com: no such host" } };
      if (!force && key === "env") return { status: 409, body: { error: "env_var_set", message: "GEMINI_API_KEY is set in Windows' environment variables for your account, and that copy always wins. Change or remove it there, then restart June." } };
      if (!force && key === "noapi")
        return { status: 422, body: { error: "invalid_key", message: "Generative Language API has not been used in project 381294411 before or it is disabled. Enable it by visiting https://console.developers.google.com/apis/api/generativelanguage.googleapis.com/overview?project=381294411 then retry." } };
      if (!force && key.length < 20) return { status: 422, body: { error: "invalid_key", message: "That is not a Gemini API key. Copy the whole key from Google AI Studio: one line of letters, digits, dashes and underscores." } };
      if (!force && !/^AIza[0-9A-Za-z_-]{35}$/.test(key)) return { status: 422, body: { error: "invalid_key", message: "API key not valid. Please pass a valid API key." } };
      const refused = restartRefusal("Saving the key");
      if (refused) return refused;
      brains = brains.map((b) => (b.id === "gemini" ? { ...b, signed_in: true, note: "" } : b));
      setupState = { ...setupState, gemini_key: true, brain_ready: true };
      // The answer goes out whether or not the restart then starts, as answerRestarting's does: the key is written either way.
      goDown(true);
      return { status: 200, body: { ok: true, restarting: true } };
    }
    if (method === "DELETE" && path === "/setup/gemini-key") {
      const refused = restartRefusal("Removing the key");
      if (refused) return refused;
      brains = brains.map((b) => (b.id === "gemini" ? { ...b, signed_in: false } : b));
      setupState = { ...setupState, gemini_key: false, brain_ready: brains.some((b) => b.signed_in) };
      goDown(true);
      return { status: 200, body: { ok: true, restarting: true } };
    }
    if (method === "POST" && path === "/setup/mic-settings") return { status: 204, body: null };
    // The restart setup owes is put off while anything downloads, and carried out once the queue is empty, as the real route does.
    if (method === "POST" && path === "/setup/complete") {
      if (canned.completeFails) return { status: 500, body: { error: "save_failed", message: "open C:\\Users\\you\\AppData\\Local\\june\\june-config.json: The process cannot access the file because it is being used by another process." } };
      const pending = setupState.restart_pending;
      const restarting = pending && !recording && !busy();
      setupState = { ...setupState, done: true };
      if (restarting) goDown(true);
      else if (pending) restartWhenIdle = true;
      return { status: 200, body: { restarting } };
    }
    // As lifecycleRoutes answers it: refused for what a restart would cut short, except while a restart is already under way, when asking again only has the replacement show its window.
    if (method === "POST" && path === "/restart") {
      if (stopping()) return { status: 202, body: { restarting: true, pid: 4242 } };
      if (recording) return { status: 409, body: { error: "recording", message: "Restarting June now would end the meeting recording, and the rest of the call would not be recorded. Restart once the meeting is over." } };
      if (busy()) return { status: 409, body: { error: "downloading", message: "Restarting June now would stop the local features it is downloading. Restart once they finish, or cancel the download first." } };
      if (!goDown(true)) return { status: 500, body: { error: "restart_failed", message: "June could not restart: the replacement daemon could not be started: Access is denied." } };
      return { status: 202, body: { restarting: true, pid: 4242 } };
    }
    if (method === "GET" && path === "/components" && components) return { status: 200, body: components };
    // Starts the features the daemon marks background, as POST /components/background does when the machine is plugged in.
    if (method === "POST" && path === "/components/background" && components) {
      const started = components.features.filter((x) => x.background && x.state === "not_installed");
      for (const x of started) {
        x.state = "queued";
        queue.push(x.id);
      }
      runQueue();
      return { status: 200, body: { queued: started.map((x) => x.id) } };
    }
    const feature = /^\/components\/([^/]+)(\/install|\/cancel)?$/.exec(path);
    const f: Feature | undefined = feature && components ? components.features.find((x) => x.id === decodeURIComponent(feature[1])) : undefined;
    if (feature && components && !f) return { status: 404, body: { error: "no such feature" } };
    if (f && components && method === "POST" && feature?.[2] === "/install") {
      if (f.state === "queued" || f.state === "installing") return { status: 202, body: {} };
      f.state = "queued";
      f.error = "";
      queue.push(f.id);
      runQueue();
      return { status: 202, body: {} };
    }
    if (f && components && method === "POST" && feature?.[2] === "/cancel") {
      if (running?.id === f.id) {
        clearInterval(running.timer);
        running = undefined;
      }
      queue.splice(0, queue.length, ...queue.filter((id) => id !== f.id));
      f.state = "not_installed";
      emit?.({ id: f.id, type: "component", text: "cancelled", detail: "{}", failed: false });
      runQueue();
      return { status: 204, body: null };
    }
    if (f && components && method === "DELETE" && !feature?.[2]) {
      f.state = "not_installed";
      if (f.needs_restart) {
        components.restart_pending = true;
        setupState = { ...setupState, restart_pending: true };
      }
      return { status: 200, body: { restart_pending: components.restart_pending } };
    }
    if (method === "GET" && path === "/update" && update) return { status: 200, body: update };
    if (method === "POST" && path === "/update" && update) {
      if (recording) return { status: 409, body: { error: "recording", message: "Updating June now would end the meeting recording, and the rest of the call would not be recorded. Update once the meeting is over." } };
      if (busy()) return { status: 409, body: { error: "downloading", message: "Updating June now would stop the local features it is downloading. Update once they finish, or cancel the download first." } };
      runUpdate();
      return { status: 202, body: update };
    }
    if (method === "GET" && path === "/voices/library") return canned.voiceLibrary ? { status: 200, body: { voices: canned.voiceLibrary } } : { status: 503, body: {} };
    if (method === "GET" && path === "/voices") return { status: 200, body: { voices: canned.voices ?? [], models: canned.models ?? [] } };
    // Picking a voice or a Live model in the mock answers the roster with that one marked, so the section behaves the way it does against a real daemon rather than freezing on its first answer. A body names one or the other, never both, same as the real route.
    if (method === "POST" && path === "/voices") {
      const { name, model } = body as { name?: string; model?: string };
      if (model) {
        canned = { ...canned, models: (canned.models ?? []).map((m) => ({ ...m, current: m.name === model })) };
        return { status: 200, body: { voices: canned.voices ?? [], models: canned.models } };
      }
      // Held, so the GET that follows a change answers with it.
      canned = { ...canned, voices: (canned.voices ?? []).some((v) => v.name === name) ? canned.voices : [...(canned.voices ?? []), { name: name ?? "", trait: "", current: false, studio: false }] };
      canned = { ...canned, voices: canned.voices!.map((v) => ({ ...v, current: v.name === name })) };
      return { status: 200, body: { voices: canned.voices, models: canned.models ?? [] } };
    }
    // Nothing can be played in a browser, so the mock reports a machine with no speaker, which is a real answer the section already knows how to say.
    if (method === "POST" && path === "/voices/preview") return { status: 503, body: {} };
    if (method === "GET" && path === "/settings") return { status: 200, body: { ...emptySettings, ...settingsState } };
    if (method === "POST" && path === "/settings") {
      const { autostart, ...rest } = (body ?? {}) as Partial<SettingsView> & { autostart?: boolean };
      // Start-at-sign-in is written through /settings and read back through /setup, as on the daemon.
      if (autostart !== undefined) setupState = { ...setupState, autostart };
      settingsState = { ...settingsState, ...rest };
      return { status: 200, body: { ...emptySettings, ...settingsState } };
    }
    if (method === "GET" && path === "/usage") return { status: 200, body: canned.usage ?? { today: { providers: [], models: [] }, week: { providers: [], models: [] }, days: [], recent: [] } };
    if (method === "GET" && path === "/routines") return { status: 200, body: { routines } };
    if (method === "POST" && path === "/routines") {
      const made: Routine = { id: `r-${nextRoutineID++}`, ...(body as { text: string; schedule: string }), enabled: true, last_run: "", last_answer: "" };
      routines = [made, ...routines];
      return { status: 201, body: { id: made.id } };
    }
    if (method === "DELETE" && routineID) {
      routines = routines.filter((r) => r.id !== decodeURIComponent(routineID[1]));
      return { status: 204, body: null };
    }
    if (method === "POST" && routineRun) {
      // The daemon answers 202 the moment the run has started and knows neither when it will end nor what it will say; both come back minutes later as a "notice" event (see internal/ipc/routines.go), so nothing about the routine changes here.
      return { status: 202, body: { id: decodeURIComponent(routineRun[1]) } };
    }
    // An answer to a notice; nothing here fires the "notice" event the real Act does, since a fixture that wants to show one arriving already dispatches progress.eventArrived directly (see store.test.ts).
    if (method === "POST" && noticeAction) return { status: 200, body: null };
    if (method === "GET" && path === "/habits" && habits) return { status: 200, body: habits };
    if (method === "POST" && habitChange && habits) {
      const [, id, change] = habitChange;
      if (!habits.some((h) => h.id === Number(id))) return { status: 404, body: null };
      habits = change === "forget" ? habits.filter((h) => h.id !== Number(id)) : habits.map((h) => (h.id === Number(id) ? { ...h, state: change === "yes" ? "on" : "off" } : h));
      return { status: 204, body: null };
    }
    if (method === "GET" && path === "/rules" && rules) return { status: 200, body: rules };
    if (method === "POST" && ruleChange && rules) {
      const [, id, change] = ruleChange;
      if (!rules.some((r) => r.id === Number(id))) return { status: 404, body: null };
      rules = change === "forget" ? rules.filter((r) => r.id !== Number(id)) : rules.map((r) => (r.id === Number(id) ? { ...r, on: change === "on" } : r));
      return { status: 204, body: null };
    }
    if (method === "GET" && path === "/status") return { status: 200, body: { paused, paused_until: pausedUntil } };
    if (method === "POST" && path === "/pause") {
      const minutes = (body as { minutes?: number } | undefined)?.minutes ?? 0;
      paused = true;
      pausedUntil = minutes > 0 ? new Date(Date.now() + minutes * 60_000).toISOString() : "";
      return { status: 200, body: "paused" };
    }
    if (method === "POST" && path === "/resume") {
      paused = false;
      pausedUntil = "";
      return { status: 200, body: "resumed" };
    }
    if (method === "POST" && path === "/dictate/start") return { status: 202, body: { id: "dictate-1" } };
    if (method === "POST" && path === "/dictate/stop") return { status: 200, body: { text: canned.dictateText ?? "send this thought" } };
    return { status: 404, body: null };
  };

  // RTK Query hands its fetch a Request object rather than a string, so the call is read off whichever of the two arrived.
  return async (input: RequestInfo | URL, init?: RequestInit) => {
    const asRequest = typeof input === "object" && input !== null && "url" in input ? (input as Request) : undefined;
    const url = new URL(asRequest ? asRequest.url : String(input));
    const method = ((asRequest ? asRequest.method : init?.method) ?? "GET").toUpperCase();
    let sent = "";
    if (asRequest) sent = await asRequest.clone().text();
    else if (typeof init?.body === "string") sent = init.body;
    const body = sent ? JSON.parse(sent) : undefined;
    // A restarting daemon is not there at all once its shutdown is over, which fetch says by throwing rather than by any status.
    if (Date.now() >= stoppingUntil && Date.now() < downUntil) throw new TypeError("Failed to fetch");
    calls.push({ method, path: url.pathname, body });
    if (fails.has(`${method} ${url.pathname}`) || (canned.refuses && method !== "GET")) return new Response("no", { status: 500 });
    // The one route that takes its time: the real one listens for three seconds before it answers.
    if (method === "POST" && url.pathname === "/setup/mic-test") {
      const mic = canned.mic ?? { device: "Microphone Array (Realtek Audio)", heard: true, peak: 0.42, consent: "allowed" };
      const ms = canned.micMs ?? 3000;
      playLevels(mic.heard, ms);
      await new Promise((done) => setTimeout(done, ms));
      return new Response(JSON.stringify(mic), { status: 200, headers: { "Content-Type": "application/json" } });
    }
    const { status, body: out } = answer(method, url.pathname, body, url.searchParams);
    if (out === null) return new Response(null, { status });
    if (typeof out === "string") return new Response(out, { status });
    return new Response(JSON.stringify(out), { status, headers: { "Content-Type": "application/json" } });
  };
}

/** A day counted back from now, so the fixtures below always read as "today", "yesterday" and "last week" whenever they are opened rather than drifting into a fixed date in the past. Input: how many days back, and the hour and minute of that day. Output: the RFC3339 string the daemon would have sent. */
function ago(days: number, hour = 9, minute = 0): string {
  const d = new Date();
  d.setDate(d.getDate() - days);
  d.setHours(hour, minute, 0, 0);
  return d.toISOString();
}

/** The date part of a day counted back from now, which is what /days and /days/{date} are keyed by. */
function day(days: number): string {
  const d = new Date();
  d.setDate(d.getDate() - days);
  return isoDay(d);
}

/** The local features as GET /components reports them, on a Windows laptop with a small NVIDIA card, or with gpu false on one without, which gets the CPU build and the small whisper model. Sizes are the manifest's own. Input: whether there is an NVIDIA card, and the state to give each feature by id (not_installed for any left out). Output: the body. */
function featuresFixture(gpu: boolean, states: Record<string, Feature["state"]> = {}): Components {
  const feature = (id: string, title: string, variant: string, download: number, disk: number, more: Partial<Feature> = {}): Feature => ({
    id,
    title,
    variant,
    download_bytes: download,
    disk_bytes: disk,
    state: states[id] ?? "not_installed",
    error: "",
    requires: [],
    needs_restart: false,
    ...more,
  });
  return {
    platform: {
      os: "windows",
      gpu: gpu ? { vendor: "nvidia", name: "NVIDIA GeForce RTX 3050 Laptop GPU", vram_mb: 4096, driver: "581.57" } : { vendor: "intel", name: "Intel Iris Xe Graphics", vram_mb: 128, driver: "31.0.101.4502" },
      vulkan: true,
      free_bytes: 182_000_000_000,
      ram_mb: 16084,
    },
    features: [
      gpu
        ? feature("transcribe", "Voice typing & meeting transcripts", "cuda", 2_209_187_442, 2_730_000_000)
        : feature("transcribe", "Voice typing & meeting transcripts", "cpu", 509_847_299, 560_000_000, { background: true }),
      feature("speakers", "Who said what", "cpu", 61_056_987, 70_000_000, { requires: ["transcribe"], background: true }),
      feature("memory", "Smarter memory search", "vulkan", 366_802_356, 400_000_000, { needs_restart: true }),
      feature("summaries", "On-device summaries", "vulkan", 2_874_692_596, 2_900_000_000, { needs_restart: true }),
    ],
    restart_pending: false,
  };
}

/** Made-up library voices for ?mock=1, so the picker has enough to search. */
function madeUpVoices(): LibraryVoice[] {
  const accents = [["en-IN", "Indian English"], ["en-US", "General American"], ["en-GB", "London English"], ["hi-IN", "Standard Hindi"], ["ja-JP", "Tokyo Japanese"]];
  const studio = ["Iapetus", "Kore", "Puck"].map((name, i) => ({ id: name.toLowerCase(), name, language: "en-US", accent: "General American", gender: i === 1 ? "female" : "male", pitch: "medium", description: "A studio voice." }));
  return studio.concat(
    accents.flatMap(([language, accent]) =>
      ["Podcaster", "Narrator", "Teacher", "Coach"].flatMap((who) => [1, 2, 3, 4, 5, 6].map((n) => ({ id: `${language.toLowerCase()}-${who.toLowerCase()}-${n}`, name: `${who} ${n}`, language, accent, gender: n % 2 ? "male" : "female", pitch: ["low", "medium", "high"][n % 3], description: `${who} voice. Warm and unhurried.` }))),
    ),
  );
}

/** What ?mock=1 shows: enough of every screen to see the design working — a conversation with an answer, its sources and a failed ask; work of both kinds; a recording with real minutes; a day's page; brains signed in and not; and a week of token use. This is the only fixture the browser mode has, because its whole job is to make one page look at. */
/** Work and a page June really wrote about it from an invented list, moved to four minutes ago. 0 is the first one's work without its page. */
/** An invented earlier day, three days back, and today: stretches of ten minutes from half past eight, the earlier day until six and today until now, in blocks of uneven weight with breaks between them, each block for one of the goals. With thin today is only its first twenty minutes. */
function dayOf(goals: string[], thin = false): Day[] {
  return [3, 0].map((back) => {
    const stretches: Day["stretches"] = [];
    const start = new Date().setHours(8, 30, 0, 0) - back * 86_400_000;
    const end = back ? start + 9.5 * 3_600_000 : Date.now();
    for (let n = 0, t = start; t + 600_000 <= end && !(thin && !back && n > 1); n++, t += 600_000) {
      const block = Math.floor(n / 8) + back;
      // The end of every block and the hour after one is a break.
      if (n % 8 > 5 || new Date(t).getHours() === 13) continue;
      const weight = 0.25 + 0.75 * Math.abs(Math.sin(block * 2.3 + 0.6));
      stretches.push({ at: new Date(t).toISOString(), seen: Math.max(1, Math.round(9 * weight * (0.7 + 0.3 * Math.abs(Math.sin(n * 1.7))))), goal: goals[(block * 2 + (block >> 1)) % (goals.length || 1)] ?? "" });
    }
    return { date: isoDay(new Date(start)), stretches };
  });
}

/** What June says, what she got ready and the goals on the quiet evening, written by hand. The other moments get a goal for each project folder. */
const evening: Pick<WorkPage, "lead" | "ahead" | "goals"> = {
  lead: "Lantern reads nested quotes now. Ledgerly is halfway to Node 24.",
  ahead: "I have listed the three packages that hold the upgrade back, with the versions that fix them.",
  goals: [
    { id: "g1", name: "Lantern", items: ["session:1", "job:2"] },
    { id: "g2", name: "Ledgerly", named_by_owner: true, items: ["session:3"] },
  ],
};

/** How long a pressed step runs in the mock, in milliseconds. */
const STEP_MS = 2500;

/** The steps June offers in the invented moments, by moment and by item. */
const STEPS: Record<number, Record<string, PagePart["offer"]>> = {
  2: { "session:3": { kind: "ask", label: "Draft the note to Olu", goal: "Write a short note to Olu on where the Node 24 upgrade stands and what is left.", dir: "" } },
  3: { "session:3": { kind: "ask", label: "Draft the note to Ravi", goal: "Write a short note to Ravi saying whether signup is ready for the 16:00 call.", dir: "" } },
};

function moment(n: number): { work: WorkItem[]; page?: WorkPage; day?: Day[] } {
  const { items, page } = pages[Math.max(0, n - 1)] as unknown as { items: WorkItem[]; page: WorkPage };
  const moved = (at: string) => new Date(Date.parse(at) + Date.now() - 4 * 60_000 - Date.parse(page.at)).toISOString();
  const dirs = [...new Set(items.flatMap((i) => (i.dir ? [i.dir] : [])))];
  const name = (dir: string) => dir.split("/").pop()!;
  const said = n === 2 ? evening : { goals: dirs.map((d, n) => ({ id: `g${n + 1}`, name: name(d), items: items.filter((i) => i.dir === d).map((i) => i.id) })) };
  return { day: dayOf(said.goals!.map((g) => g.id)), work: items.map((i) => ({ ...i, ...(i.id.startsWith("session:") ? { source: "session" as const, resume: `claude --resume ${i.id.slice(8)}` } : {}), last_at: moved(i.last_at) })), page: n > 0 ? { ...page, ...said, at: moved(page.at), parts: page.parts.map((p) => ({ ...p, when: p.when && moved(p.when), offer: STEPS[n]?.[p.item] ?? p.offer })) } : undefined };
}

export const demo: Canned = {
  ...moment(1),
  habits: [
    { id: 2, says: "List the new orders and what is due today.", where: "shop.example.com/orders", when: "every day at 7:45", state: "offered" },
    { id: 1, says: "Write notes on the pull requests opened since yesterday.", where: "code.example.com/pulls", when: "on weekdays at 9:15", state: "on" },
  ],
  rules: [
    { id: 3, says: "acme/widgets: June no longer reviews its pull requests ahead. You put off or left the last 5.", on: true },
    { id: 2, says: "lantern: June no longer gets ahead on the coding sessions there. You put off or left the last 5.", on: true },
    { id: 1, says: "New tasks from calls: June no longer alerts you. You put off or left the last 6.", on: false },
  ],
  conversations: [
    { id: "c1", title: "Flights to Zurich", brain: "claude", last: "Both are refundable until the 12th.", updated: ago(0, 15, 12) },
    { id: "c2", title: "Meridian statement pattern analysis", brain: "claude", last: "She wants the file before Friday.", updated: ago(0, 11, 40) },
    { id: "c3", title: "What Vexil asked for on the call", brain: "claude", last: "The legal review, and the numbers behind table 4.", updated: ago(1, 17, 5) },
    { id: "c4", title: "Rewriting the onboarding note", brain: "codex", last: "Shorter, and without the second heading.", updated: ago(3, 10, 20) },
    { id: "c5", title: "Why the nightly loop stopped", brain: "claude", last: "It ran out of disk at 02:14.", updated: ago(9, 22, 30) },
    { id: "c6", title: "Reordering the slide deck", brain: "claude", last: "", updated: ago(0, 15, 30) },
  ],
  runningJob: {
    id: "act-1",
    conversationId: "c6",
    goal: "Move the Risk slide before Mitigation in the review deck",
    steps: [
      { text: "Clicking Slide 4", expect: 'an item labelled "Risk" is showing', outcome: "pass", why: 'the change came: found "Risk"' },
      { text: "Dragging Slide 4 above Slide 3", expect: 'the title contains "Risk, Mitigation"' },
    ],
  },
  turns: {
    c1: {
      id: "c1",
      title: "Flights to Zurich",
      brain: "claude",
      turns: [
        { id: "t1", role: "you", text: "what did she say about the deadline for the Zurich trip?", kind: "ask", evidence: [], tools: [], when: ago(0, 15, 10), reason: "" },
        {
          id: "t2",
          role: "june",
          text: "Friday, and she meant end of the working day rather than midnight.\n\nShe also said the flights can wait until the statement is signed off, so there is no need to book before Wednesday.",
          kind: "ask",
          evidence: [
            { title: "Meridian statement pattern analysis", meta: "meeting · yesterday", body: "the deadline is Friday, close of business — not midnight, please" },
            { title: "A note you wrote", meta: "note · 2 days ago", body: "flights can wait until sign-off" },
          ],
          tools: ["query_memory", "recall"],
          when: ago(0, 15, 11),
          reason: "",
        },
        { id: "t3", role: "you", text: "and are the two I looked at still refundable?", kind: "ask", evidence: [], tools: [], when: ago(0, 15, 12), reason: "" },
        {
          id: "t4",
          role: "june",
          text: "Both are refundable until the 12th. After that the LX flight keeps half the fare and the BA one keeps all of it.",
          kind: "ask",
          evidence: [{ title: "Browser · Skyscanner", meta: "seen · 3 days ago", body: "Refundable until 12 Sep · after that 50% retained" }],
          tools: ["query_memory"],
          when: ago(0, 15, 13),
          reason: "",
        },
        {
          id: "t5",
          role: "june",
          text: '{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"},"request_id":"req_011CS4"}',
          kind: "error",
          evidence: [],
          tools: [],
          when: ago(0, 15, 20),
          reason: "The model was too busy to answer. Ask again in a moment.",
        },
        { id: "t6", role: "you", text: "put the two fares in a table, and show me the retry you used against the overload", kind: "ask", evidence: [], tools: [], when: ago(0, 15, 21), reason: "" },
        {
          id: "t7",
          role: "june",
          text: [
            "| Flight | Refundable until | Kept after |",
            "| --- | --- | --- |",
            "| LX | 12 Sep | 50% |",
            "| BA | 12 Sep | 100% |",
            "",
            "The kept fraction after the 12th is $f = 1 - r$, where $r$ is the refund rate — so LX keeps $f = 0.5$ and BA keeps $f = 1$.",
            "",
            "This is the retry that waited out the overload:",
            "```js",
            "for (let i = 0; i < 3; i++) {",
            "  const res = await ask(question);",
            "  if (res.ok) break;",
            "  await sleep(2 ** i * 1000);",
            "}",
            "```",
          ].join("\n"),
          kind: "ask",
          evidence: [],
          tools: [],
          when: ago(0, 15, 22),
          reason: "",
        },
      ],
    },
  },
  tasks: [
    { id: "11", title: "Send the Meridian file to legal", source: "noticed", when: ago(0, 11, 40), done: false, conversation_id: "", detail: `Meridian statement pattern analysis, ${day(0)}`, owner: "me" },
    { id: "task-12", title: "Book the Zurich flight before the 12th", source: "you", when: ago(0, 9, 0), done: false, conversation_id: "c1", detail: "you said", owner: "me" },
    { id: "13", title: "Ask Vexil for the numbers behind table 4", source: "noticed", when: ago(1, 17, 5), done: false, conversation_id: "", detail: `Meridian statement pattern analysis, ${day(1)}`, owner: "me" },
    { id: "task-14", title: "Rewrite the onboarding note without the second heading", source: "you", when: ago(3, 10, 20), done: false, conversation_id: "c4", detail: "you said", owner: "me" },
    { id: "task-15", title: "Clear the disk the nightly loop filled", source: "you", when: ago(9, 22, 30), done: true, conversation_id: "c5", detail: "you said", owner: "me" },
    // Raised by a meeting but not the user's own — this is the "Watching" section: one clearly someone else's, one nobody named.
    { id: "16", title: "Re-run the source data once the directory is updated", source: "noticed", when: ago(0, 11, 40), done: false, conversation_id: "", detail: `Meridian statement pattern analysis, ${day(0)}`, owner: "them" },
    { id: "17", title: "Write up what the cap was costing", source: "noticed", when: ago(1, 9, 45), done: false, conversation_id: "", detail: `Daily standup, ${day(1)}`, owner: "unclear" },
  ],
  transcripts: {
    r1: Array.from({ length: 240 }, (_, i) => ({
      at_s: i * 11,
      speaker: i === 5 ? "unheard" : ["call:S1", "me", "call:S2", "me"][i % 4],
      text: ["Legal will not sign anything before Friday, so what we show them this week has to hold up by itself.", "Then I will list the ones that do not fit separately, and leave the template as it is.", "And table 4 stays until the source is run again?", "Yes. I will send the whole file at once."][i % 4],
    })),
  },
  meetings: [
    { id: "r5", title: "", when: ago(0, 14, 5), duration_s: 1260, attendees: [], minutes: "", recording: "r5", state: "writing", has_transcript: false, has_sound: true, can_retry: false },
    { id: "r4", title: "", when: ago(0, 12, 30), duration_s: 960, attendees: [], minutes: "", recording: "r1", state: "no_minutes", why: "The model's allowance is used up for now.", has_transcript: true, has_sound: true, can_retry: true },
    {
      recording: "r1",
      has_transcript: true,
      has_sound: true,
      id: "m1",
      title: "Meridian statement pattern analysis",
      when: ago(0, 11, 0),
      duration_s: 2820,
      attendees: [
        { name: "Zemna Braxen", heard_only: false },
        { name: "Vexil Quorin", heard_only: false },
        { name: "Turnek", heard_only: true },
      ],
      minutes: [
        "# Meridian statement pattern analysis",
        "The call was about which of the 240 statements actually follow the agreed template, and what to do about the ones that do not. Vexil opened by saying legal will not sign anything before Friday, so the shape of the argument matters more this week than the wording of it.",
        "## What was decided",
        "- The template stays as it is, and the statements that do not fit it are listed separately rather than forced into a section.",
        "- Table 4 keeps its current numbers until the source data is re-run.",
        "- Legal sees the whole file at once, not section by section.",
        "## What was said",
        "Vexil walked through the eleven statements that fail the template. Nine of them fail because they name a team that is not in the project directory; the other two are written as future plans, which belong in a different part of the file entirely.",
        "Turnek asked whether the eleven should be dropped. The answer was no: they are still statements, and dropping them would change the denominator every other number in the paper is worked out against.",
        "## Action items",
        "- send the file to legal before Friday, close of business",
        "- ask Vexil for the numbers behind table 4",
        "- re-run the source data once the directory is updated",
        "## What is still open",
        "Whether the two future plans belong in this paper at all. Nobody had the template to hand and it was left for the next call.",
      ].join("\n"),
    },
    { id: "r3", title: "", when: ago(1, 16, 0), duration_s: 45, attendees: [], minutes: "", recording: "r3", state: "silent", has_transcript: false, has_sound: true, can_retry: true },
    {
      id: "m2",
      title: "Daily standup",
      when: ago(1, 9, 30),
      duration_s: 900,
      attendees: [
        { name: "Zemna Braxen", heard_only: false },
        { name: "Vexil", heard_only: false },
      ],
      minutes: [
        "## What was said",
        "- The retrieval work landed and the excerpt cap is gone.",
        "- The window rebuild is the week's main thread.",
        "## Action items",
        "- write up what the cap was costing",
      ].join("\n"),
    },
  ],
  days: [
    { date: day(0), title: "", has_page: false, seen: 212, meetings: 2, meeting_minutes: 62 },
    { date: day(1), title: "A long day of Meridian work.", has_page: true, seen: 366, meetings: 5, meeting_minutes: 140 },
    { date: day(2), title: "", has_page: true, seen: 288, meetings: 3, meeting_minutes: 95 },
    { date: day(8), title: "", has_page: true, seen: 120, meetings: 1, meeting_minutes: 28 },
  ],
  pages: {
    [day(1)]: {
      date: day(1),
      heading: "366 things seen · 5 calls, 140 min",
      brief: "Two calls before lunch, both about the Meridian statements, and the file is owed to legal by Friday. Nothing else is due today.",
      close: "",
      page: [
        "You spent the morning on the Meridian statements, and most of it on the eleven that do not fit the agreed template.",
        "The call with Vexil settled the shape of the argument rather than the wording: the eleven stay in, listed separately, because dropping them would move the denominator under every other number in the paper. Turnek wanted them dropped and was talked out of it.",
        "The afternoon went to the flights. You looked at two, both refundable until the 12th, and booked neither — the trip depends on legal signing off, and legal will not look at anything before Friday.",
        "The evening was the window rebuild. The retrieval work from last week is holding: nothing you searched for came back empty.",
      ].join("\n"),
      you: [],
      tasks: [
        { id: "11", title: "Send the Meridian file to legal", done: false, status: "open", owner: "me" },
        { id: "13", title: "Ask Vexil for the numbers behind table 4", done: false, status: "open", owner: "me" },
        { id: "task-15", title: "Clear the disk the nightly loop filled", done: true, status: "done", owner: "me" },
      ],
    },
  },
  routines: [
    {
      id: "1",
      text: "tell me the one thing I must do today",
      schedule: "weekdays at 8",
      enabled: true,
      last_run: ago(0, 8, 0),
      last_answer: "Send the Meridian file to legal — Vexil said Friday, close of business.",
    },
    { id: "2", text: "tell me if anything is on fire", schedule: "every 3 hours", enabled: true, last_run: ago(0, 6, 0), last_answer: "NOTHING" },
    { id: "3", text: "when Vexil replies about the venue, tell me", schedule: "when Vexil replies about the venue", enabled: true, last_run: "", last_answer: "" },
  ],
  voices: [
    { name: "Iapetus", trait: "Clear", current: true, studio: true },
    { name: "Sulafat", trait: "Warm", current: false, studio: true },
    { name: "Algenib", trait: "Gravelly", current: false, studio: true },
    { name: "Puck", trait: "Upbeat", current: false, studio: true },
    { name: "Sadaltager", trait: "Knowledgeable", current: false, studio: true },
  ],
  voiceLibrary: madeUpVoices(),
  models: [
    { name: "gemini-3.1-flash-live-preview", label: "Gemini 3.1 Flash Live", trait: "Fast — about two seconds to first word, one tone, hears everything", current: true, library: false },
    { name: "gemini-4-live", label: "Gemini 4 Live", trait: "Quick, and the best company", current: false, library: true },
    { name: "gemini-3.8-live", label: "Gemini 3.8 Live", trait: "Always decides whether the audio was meant for it, and cannot be told not to", current: false, library: false },
    { name: "gemini-2.5-flash-native-audio-preview-12-2025", label: "Gemini 2.5 Native Audio", trait: "Warm — five to eight seconds, but it has moods and can ignore the room", current: false, library: false },
  ],
  brains: [
    {
      id: "claude",
      name: "Claude",
      signed_in: true,
      account: "max",
      models: ["opus", "sonnet", "haiku"],
      model: "opus",
      note: "",
      default: true,
      limits: [
        { window: "5h", used_fraction: 0.42, resets_at: new Date(Date.now() + 3 * 3600000 + 56 * 60000).toISOString(), source: "claude-cli" },
        { window: "weekly", used_fraction: 0.93, resets_at: new Date(Date.now() + 3 * 86400000).toISOString(), source: "claude-cli" },
      ],
      limits_at: new Date().toISOString(),
    },
    { id: "codex", name: "Codex", signed_in: true, account: "plus", models: ["gpt-5.5", "gpt-5.5-mini"], model: "gpt-5.5", note: "", default: false },
    { id: "gemini", name: "Gemini", signed_in: false, account: "", models: [], model: "", note: "set GEMINI_API_KEY in ~/.config/june/env", default: false },
  ],
  setup: { ...finishedSetup, version: "0.2.0", default_brain: "claude" },
  components: featuresFixture(true, { transcribe: "installed", memory: "external" }),
  settings: {
    data_dir: "/home/you/.june",
    store_bytes: 22020096,
    recordings_bytes: 481247232,
    models_bytes: 1288490188,
    voice_model: "whisper-small",
    brain: "Claude, opus",
    embed_model: "embeddinggemma-300m",
    meetings_enabled: true,
    capture_enabled: true,
    keep_audio_days: -1,
    daemon_started: ago(0, 7, 42),
    version: "dev",
    hotkey: "<Control><Alt>space",
  },
  usage: {
    most_for: "asks",
    today: {
      providers: [
        { provider: "claude", calls: 14, input_tokens: 184000, output_tokens: 9200, total_tokens: 193200 },
        { provider: "codex", calls: 3, input_tokens: 41000, output_tokens: 2600, total_tokens: 43600 },
      ],
      models: [
        { provider: "claude", model: "opus", calls: 11, input_tokens: 160000, output_tokens: 8100, total_tokens: 168100 },
        { provider: "claude", model: "sonnet", calls: 3, input_tokens: 24000, output_tokens: 1100, total_tokens: 25100 },
        { provider: "codex", model: "gpt-5.5", calls: 3, input_tokens: 41000, output_tokens: 2600, total_tokens: 43600 },
      ],
    },
    week: {
      providers: [
        { provider: "claude", calls: 96, input_tokens: 1240000, output_tokens: 61000, total_tokens: 1301000 },
        { provider: "codex", calls: 22, input_tokens: 288000, output_tokens: 14000, total_tokens: 302000 },
      ],
      models: [],
    },
    days: [
      { day: day(6), calls: 12, total_tokens: 141000 },
      { day: day(5), calls: 21, total_tokens: 264000 },
      { day: day(4), calls: 9, total_tokens: 98000 },
      { day: day(3), calls: 18, total_tokens: 233000 },
      { day: day(2), calls: 24, total_tokens: 311000 },
      { day: day(1), calls: 17, total_tokens: 219000 },
      { day: day(0), calls: 17, total_tokens: 236800 },
    ],
    recent: [
      {
        id: 1,
        when: ago(0, 15, 13),
        provider: "claude",
        model: "opus",
        channel: "text",
        input_tokens: 41200,
        output_tokens: 640,
        total_tokens: 41840,
        duration_ms: 8400,
        question: "and are the two I looked at still refundable?",
        cached_input_tokens: 33000,
      },
      {
        id: 2,
        when: ago(0, 15, 11),
        provider: "claude",
        model: "opus",
        channel: "text",
        input_tokens: 38600,
        output_tokens: 1120,
        total_tokens: 39720,
        duration_ms: 11200,
        question: "what did she say about the deadline for the Zurich trip?",
        cached_input_tokens: 28400,
      },
      {
        id: 3,
        when: ago(0, 11, 58),
        provider: "claude",
        model: "sonnet",
        channel: "dream",
        input_tokens: 9800,
        output_tokens: 320,
        total_tokens: 10120,
        duration_ms: 2400,
        question: "summarise the Meridian call",
        cached_input_tokens: 0,
      },
      {
        id: 4,
        when: ago(0, 10, 12),
        provider: "codex",
        model: "gpt-5.5",
        channel: "text",
        input_tokens: 14200,
        output_tokens: 900,
        total_tokens: 15100,
        duration_ms: 90000,
        question: "rewrite the onboarding note without the second heading",
        cached_input_tokens: 4100,
      },
      {
        id: 5,
        when: ago(0, 9, 4),
        provider: "claude",
        model: "opus",
        channel: "voice",
        input_tokens: 2100,
        output_tokens: 180,
        total_tokens: 2280,
        duration_ms: 1900,
        question: "what time is the standup",
        cached_input_tokens: 0,
      },
    ],
  },
};

/** Whether this page was asked to run against the fake daemon. Input: the page's query string. Output: true only for ?mock=1, so nothing but that one spelling ever takes the real window off the real daemon. */
export function wantsMock(search: string): boolean {
  return new URLSearchParams(search).get("mock") === "1";
}

/** The steps a daemon with none of the four ways to answer set up sends, for ?firstrun=1 to show the panel Settings draws while June cannot answer yet. */
const firstRunSteps = {
  gemini_key: false,
  codex_login: false,
  claude_cli: false,
  local_model: false,
  steps: ["Set GEMINI_API_KEY in ~/.config/june/env.", "Or sign in with the Claude CLI: run claude login.", "Or sign in with the Codex CLI: run codex login.", "Or point JUNE_LOCAL_MODEL at a model on this machine."],
};

/** The release the ?update=1 page offers. */
const newerRelease: UpdateView = {
  current: "0.2.0",
  latest: "0.2.1",
  available: true,
  release_url: "https://github.com/M-DEV-1/june/releases/tag/v0.2.1",
  can_install: true,
  state: "idle",
  error: "",
};

/** What the page's query string asks the fake daemon to be, on top of the demo. Input: the query string. Output: the fixture.
 *
 * ?moment=1, 2, 3, 4 or 5 is a busy morning, a quiet evening, a failed job, messages to answer, or two finished reviews and a session that takes an answer on the Work page, ?moment=0 is the busy morning with nothing to write the page, ?empty=1 has no work at all, and ?many=1 has 52 items with long titles.
 * ?refuse=1 refuses every change.
 * ?firstrun=1 answers /settings and /brains as a daemon that cannot answer yet, so the panels Settings and the chat page only draw in that state can be screenshotted.
 * ?onboarding=1 is a fresh install on Windows: setup not done, Claude signed in, an expired ChatGPT login, no Gemini key, an NVIDIA laptop with no local features yet. On top of it, nobrain=1 signs everything out, chatgpt=1 keeps ChatGPT signed in (and so answering, ahead of Claude), grok=1 adds a signed-in Grok, mic=blocked or mic=silent fails the microphone test the two ways it can (mic=denied is blocked with the microphone also refusing to open), gpu=none is a machine without an NVIDIA card, and done=fail has finishing setup fail to save.
 * ?update=1 offers a newer June (update=fail has its download fail the checksum, update=linux is a machine June cannot replace itself on, update=later has the daily check find it a few seconds after the page opens).
 * ?restart=fail has every restart fail to start its replacement; restart=slow has the old daemon keep answering through twenty seconds of shutdown first, as one flushing a busy hour does.
 * ?recording=1, with any of the above, has a meeting being recorded, which every button that restarts June waits for.
 */
function fixtureFor(search: string): Canned {
  const q = new URLSearchParams(search);
  let canned: Canned = demo;
  canned = { ...canned, page: undefined, ...moment(Number(q.get("moment") ?? 1)) };
  if (q.get("refuse") === "1") canned = { ...canned, refuses: true };
  if (q.get("step") === "fail") canned = { ...canned, stepFails: true };
  // 52 items, 29 of them set aside and the rest of the added ones done, with titles of up to 400 characters.
  if (q.get("many") === "1") {
    const listed = canned.work ?? [];
    const more = Array.from({ length: Math.max(0, 52 - listed.length) }, (_, n): WorkItem => ({ id: `session:m${n}`, state: n < 29 - listed.filter((i) => i.state === "set_aside").length ? "set_aside" : "done", source: "session", title: "Look into why the export stops halfway and write down what was tried. ".repeat(1 + (n % 6)).slice(0, 400).trim(), question: n % 3 ? "Shall I go on?" : undefined, dir: "/home/you/code/tidepool", last_at: ago(n % 6, 10, n) }));
    canned = { ...canned, work: [...listed.map((i, n) => (n ? i : { ...i, title: `${i.title}. `.repeat(20).slice(0, 400) })), ...more] };
  }
  if (q.get("empty") === "1") canned = { ...canned, work: [], page: undefined, day: dayOf([], true) };
  if (q.get("firstrun") === "1") canned = { ...demo, brains: demo.brains?.map((b) => ({ ...b, signed_in: false })), settings: { ...demo.settings, first_run: firstRunSteps } };
  if (q.get("onboarding") === "1") {
    const nobrain = q.get("nobrain") === "1";
    const chatgpt = q.get("chatgpt") === "1";
    const rows: Brain[] = (canned.brains ?? []).map((b) =>
      nobrain || b.id === "gemini"
        ? { ...b, signed_in: false, limits: [], limits_note: "" }
        : b.id === "codex" && !chatgpt
          ? { ...b, signed_in: false, limits: [], limits_note: "the Codex login was refused: run codex login to sign in again" }
          : b,
    );
    // Grok signed in is the case where it must not be offered: the router sends it no questions.
    if (q.get("grok") === "1") rows.push({ id: "grok", name: "Grok", signed_in: true, account: "", models: [], model: "", note: "", default: false, limits: [], limits_note: "" });
    // Marked default the way GET /brains marks it with nothing picked: the first signed in of automaticRank (internal/ipc/brains.go), which is the one the router answers on.
    const answering = ["codex", "antigravity", "claude"].find((id) => rows.some((b) => b.id === id && b.signed_in)) ?? "";
    canned = {
      ...canned,
      setup: { ...finishedSetup, done: false, version: "0.2.0", brain_ready: answering !== "", default_brain: answering, data_dir: "C:\\Users\\you\\AppData\\Local\\june" },
      brains: rows.map((b) => ({ ...b, default: b.id === answering })),
      components: featuresFixture(q.get("gpu") !== "none"),
      mic:
        q.get("mic") === "blocked"
          ? { device: "", heard: false, peak: 0, consent: "blocked" }
          : q.get("mic") === "denied"
            ? { device: "Microphone Array (Realtek Audio)", heard: false, peak: 0, consent: "blocked", error: "IAudioClient::Initialize failed: E_ACCESSDENIED" }
            : q.get("mic") === "silent"
              ? { device: "Microphone Array (Realtek Audio)", heard: false, peak: 0.002, consent: "allowed" }
              : undefined,
      completeFails: q.get("done") === "fail",
    };
  }
  const upd = q.get("update");
  if (upd) canned = { ...canned, update: { ...newerRelease, can_install: upd !== "linux" }, updateFails: upd === "fail", updateLater: upd === "later" };
  if (q.get("restart") === "fail") canned = { ...canned, restartFails: true };
  if (q.get("restart") === "slow") canned = { ...canned, stopMs: 20_000 };
  if (q.get("recording") === "1") canned = { ...canned, recording: true };
  return canned;
}

/** Puts the fake daemon in fetch's place for a page opened with ?mock=1, so the window can be looked at in a plain browser tab with no daemon running. Input: the page's location. Output: true when the fake was installed. Called once from main.tsx before anything is rendered; on any other URL it does nothing and the window talks to the real daemon as always. What else the query string can ask for is in fixtureFor. */
export function installMock(loc: { search: string } = location): boolean {
  if (!wantsMock(loc.search)) return false;
  const canned = fixtureFor(loc.search);
  // The event stream is a fake too: whatever the fake daemon would broadcast is handed to every stream the window has open, through the same onmessage the real EventSource calls, so a download's progress or the microphone's level reaches the store by the window's own path.
  const streams = new Set<{ onmessage: ((e: MessageEvent) => void) | null }>();
  const emit = (ev: DaemonEvent) => {
    for (const s of streams) s.onmessage?.({ data: JSON.stringify(ev) } as MessageEvent);
  };
  window.fetch = daemonFetch(canned, [], emit);
  // A job in flight belongs in the store, not in fetch's fake answers, so this reaches the store directly rather than growing a second daemon fake that only ever plays back one fixed script. Loaded lazily and only here: daemonFetch above is also what the vitest suite imports for its own fake daemon, and it never triggers this path, so the test suite never pulls Redux in by way of a fixture.
  if (canned.runningJob) {
    const job = canned.runningJob;
    void import("./store").then(({ progress, store }) => {
      // Waits for the window's own start-up fetch of GET /conversations to land, so the History row the job patches (see the listener in store.ts) already exists to be patched — this file loads before main.tsx even renders the window.
      setTimeout(() => {
        store.dispatch(progress.jobSent({ conversationId: job.conversationId, goal: job.goal }));
        store.dispatch(progress.jobAccepted({ id: job.id, conversationId: job.conversationId }));
        for (const step of job.steps) {
          store.dispatch(progress.eventArrived({ id: job.id, type: "act", detail: JSON.stringify({ kind: "step", state: "stepping", text: step.text, expect: step.expect ?? "" }) }));
          if (step.outcome) {
            store.dispatch(progress.eventArrived({ id: job.id, type: "act", detail: JSON.stringify({ kind: "verified", state: "stepping", text: step.why ?? "", outcome: step.outcome }) }));
          }
        }
      }, 300);
    });
  }
  // A notice's action is likewise store state rather than a fetch answer, and is fed in as the same "notice" event the real stream would carry, so a capture shows the exact line reactToNotice in store.ts produces.
  if (canned.notice) {
    const n = canned.notice;
    void import("./store").then(({ progress, store }) => {
      setTimeout(() => {
        store.dispatch(
          progress.eventArrived({
            id: "",
            type: "notice",
            notice: { title: "", body: n.body, place: "", id: n.id, kind: n.kind, action: n.action, until: n.until },
          }),
        );
      }, 300);
    });
  }
  // A stream that connects to nothing over the network keeps the page from retrying against a closed port; it only ever carries what emit above hands it.
  window.EventSource = class {
    onmessage: ((e: MessageEvent) => void) | null = null;
    onopen: (() => void) | null = null;
    onerror: (() => void) | null = null;
    constructor() {
      streams.add(this);
      // The real daemon only says "recording" when one starts, so this stands in for a window that was open then.
      if (canned.recording) setTimeout(() => this.onmessage?.({ data: JSON.stringify({ type: "recording", text: "on" }) } as MessageEvent), 0);
    }
    close() {
      streams.delete(this);
    }
    addEventListener() {}
    removeEventListener() {}
  } as unknown as typeof EventSource;
  return true;
}
