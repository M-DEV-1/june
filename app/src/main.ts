import {
  availableMonitors,
  primaryMonitor,
  currentMonitor,
  cursorPosition,
  getCurrentWindow,
} from "@tauri-apps/api/window";
import { invoke } from "@tauri-apps/api/core";
import { applyTheme, readTheme, themeChoice } from "./shared/theme";
import { listen } from "@tauri-apps/api/event";
import { PhysicalPosition, PhysicalSize } from "@tauri-apps/api/dpi";
import {
  faceState,
  dotLabel,
  voiceStateWord,
  conversationSeparator,
  noticeActionLine,
  NOTICE_MS,
  placeholder,
  placeholderMatter,
  RESTING_PLACEHOLDER,
  sourceMeta,
  step,
  stepIconKind,
  stepLabel,
  stepSeconds,
  stepsCollapsed,
  stepsSummaryLine,
  themeFromStorage,
  type JobMeta,
  type Matter,
  type ToolStep,
  type View,
} from "./state";
// The key a clicked notice's target is left under is defined beside the code in the app window that reads it, so there is one spelling of it rather than two.
import { OPEN_AT_KEY } from "./app/state";
import { isJobLive } from "./shared/job";
import { closeNotice, nameOf, onNoticeClosed } from "./shared/notice";
import { costLine } from "./next/format";
import type { DaemonEvent, Notice } from "./shared/wire";
import { FACE_TICK_MS, face } from "./shared/faces";
import { esc, markdown } from "./markdown";
import { initialView, venueScript } from "./mock";
import {
  actPauseResume,
  actStart,
  ask,
  context,
  events,
  matters,
  jobAnswer,
  jobStop,
  codeStart,
  draftPress,
  workList,
  meetingLive,
  meetingStop,
  probe,
  setPort,
  post,
  setToken,
  startDictation,
  stopDictation,
  DictationRefused,
  voiceTypingState,
  voiceStart,
  voiceStatus,
  voiceStop,
} from "./daemon";
import { dictationKey } from "./dictate";
import { renderLevelEvent, workingRow, type LevelDetail } from "./waveform";
import { animateDots, createBar, type Bar, type BarInput } from "./bar";
import { type Box, boxModel, type Page, type Talk } from "./box";
import { boxHtml, fitDraft } from "./box-view";
import { createSurface, type Surface } from "./surface";
import * as barwork from "./barwork";
import {
  fitWindow as winplaceFitWindow,
  barPlacement,
  usableArea,
  resolveContext,
  threadMaxHeight,
  toggleWindow,
  type Desktop,
  type MonitorLike,
  type Dock,
  type PlaceContext,
  type WinLike,
} from "./winplace";

const root = document.getElementById("w") as HTMLElement;
const reduce = matchMedia("(prefers-reduced-motion: reduce)").matches;
/** How long the pointer rests on the pill before the box opens, and is away before it closes. */
const HOVER_OPEN_MS = 110;
const HOVER_CLOSE_MS = 320;
/** How long June says it is recording before it leaves the screen for the rest of the call. */
const ANNOUNCE_MS = 4000;
const barEl = document.getElementById("bar");
const boxEl = document.getElementById("box") as HTMLElement | null;

const params = new URLSearchParams(location.search);

// Fake data only when the page is opened with ?mock=1 for UI work; otherwise the window starts empty and everything on it comes from the daemon.
const mockMode = params.has("mock");

// Switches that only exist while the page is served from the Vite dev server, so a packaged build ignores them entirely. They exist so every state of this window can be driven from a URL and photographed without a keyboard: ?token= stands in for the secret Tauri hands over through invoke("ipc_token"), ?port= points the client at another port (a closed one is how the offline state is reached without stopping the user's real daemon), each ?q= asks one question — a second one is asked as a follow-up once the first is answered — ?evidence=open unfolds the evidence as soon as an answer arrives, and ?theme= forces light or dark.
const devMode = location.hostname === "localhost";
const devPort = devMode ? params.get("port") : null;
const devToken = devMode ? params.get("token") : null;
const devQuestions = devMode ? params.getAll("q") : [];
const devTheme = devMode ? params.get("theme") : null;
const devEvidenceOpen = devMode && params.get("evidence") === "open";
// ?dictate=1 opens the microphone on load and ?voice=1 starts a live session, so both states can be reached without a hand on the keyboard.
const devDictate = devMode && params.get("dictate") === "1";
const devVoice = devMode && params.get("voice") === "1";
if (devPort) setPort(devPort);

let view: View = mockMode ? initialView() : emptyView();

/** Whether the hover is open as a card. The page starts that way and wireWindow closes it into the bar. */
let cardOpen = true;
/** The call being recorded, as /meetings/live last described it. */
let call: BarInput["call"];
/** Whether the short tick is showing. */
let failed = false;
let done = false;
let doneTimer: ReturnType<typeof setTimeout> | undefined;
/** How long the tick stays up. */
const DONE_MS = 2400;

/** How loud a recording or a dictation is right now, which the view does not carry. */
let heard: LevelDetail | undefined;
/** The sound the dots move to. */
const levels = () => (view.voice ? view.voiceLevel : heard);
/** The coding jobs under way and the newest question. */
let jobs: barwork.Job[] = [];
let asked: barwork.Ask | undefined;
/** True inside the desktop shell, which reads the daemon's stream itself and hands each event to this page. */
let shellEvents = false;

const bar: Bar | undefined = barEl ? createBar(barEl, levels, reduce) : undefined;

const surfaceEl = document.getElementById("surface");
const surface: Surface | undefined = surfaceEl ? createSurface(surfaceEl, document.getElementById("sheet") as HTMLElement, reduce) : undefined;
let shown: string | undefined;

/** When June leaves the screen for the call under way, and whether the hotkey has brought it back for one use. */
let quietFrom = 0;
let summoned = false;
const away = () => call !== undefined && !summoned && Date.now() >= quietFrom;
/** Closes whatever is open. Set by the shell wiring. */
let leaveScreen: () => void = () => {};

/** Tells the bar what is true now. */
function showBar(): void {
  const gone = away();
  document.body.classList.toggle("away", gone);
  if (gone) leaveScreen();
  if (cardOpen || !bar) return;
  const voice = view.voice ? (view.voiceState === "speaking" || view.voiceState === "thinking" ? view.voiceState : "listening") : view.dictating ? "listening" : "";
  const turns = view.matters[view.current]?.turns ?? [];
  const turn = turns[turns.length - 1];
  const thinking = view.state === "asking";
  const acting = turn?.job !== undefined && isJobLive(turn.job.state);
  // A question waits until the call or the voice session is over.
  const ask = asked && !barwork.isClosed(asked) && !call && !voice ? asked : undefined;
  const said = voice === "speaking" ? turn?.a : voice === "listening" ? turn?.q : undefined;
  const words = view.notice?.title ?? said ?? (thinking || acting || voice === "thinking" ? turn?.q : ask ? page?.bar : jobs.find((j) => j.state === "running")?.title);
  const size = bar.show({ notice: view.notice !== undefined, voice, call, done, failed, words, jobs, ask, thinking, acting });
  if (boxed && boxEl) return barShown({ width: boxEl.offsetWidth, height: boxEl.offsetHeight }, false);
  if (barEl && barEl.dataset.state !== shown) {
    shown = barEl.dataset.state;
    surface?.enter(...barEl.children);
  }
  if (gone) return barShown({ width: 0, height: 0 }, true);
  barShown(size, barEl?.dataset.state === "rest");
}
/** Told the pill's size on every change, so the shell can move the clickable area with it. */
let barShown: (size: { width: number; height: number }, resting: boolean) => void = () => {};

/** Shows the tick for work that finished while the card was closed. */
function finished(broke = false): void {
  if (cardOpen) return;
  done = !broke;
  failed = broke;
  clearTimeout(doneTimer);
  doneTimer = setTimeout(() => {
    done = failed = false;
    showBar();
  }, DONE_MS);
}

/** Reads the running recording off the daemon, for the bar's name and timer. */
let callCheck: ReturnType<typeof setTimeout> | undefined;
async function syncCall(): Promise<void> {
  const read = await meetingLive();
  // A daemon that is up and did not answer says nothing about the call.
  const live = read === undefined && daemonUp && call ? { window: call.name, started_at: new Date(call.startedAt).toISOString() } : read;
  if (live && !call) {
    quietFrom = Date.now() + ANNOUNCE_MS;
    setTimeout(showBar, ANNOUNCE_MS);
  }
  const ended = !live && call !== undefined;
  call = live ? { name: live.window || "Recording a call", startedAt: Date.parse(live.started_at) } : undefined;
  if (ended) {
    summoned = false;
    armNotice(view);
  }
  clearTimeout(callCheck);
  // A daemon that dies says nothing, so a running call is asked about again.
  if (call) callCheck = setTimeout(() => void connect().then(syncCall), 60_000);
  drawBox();
}

/** June's page about the work list, from the last GET /work. */
let page: Page | null = null;
let items: barwork.WorkRow[] = [];
/** Whether the box is open, and whether the work list has been read since it opened. */
let boxed = false;
let read = false;
/** Whether the box holds the owner's conversation with June, which stays until they press Done. */
let talking = false;

/** The conversation's last turn as the box shows it: one line for the step under way, and no sign of a step that failed on the way to an answer. */
function talkNow(): Talk | undefined {
  const turns = view.matters[view.current]?.turns ?? [];
  const turn = turns[turns.length - 1];
  if (!talking || !turn) return undefined;
  const step = turn.steps?.[turn.steps.length - 1];
  const live = turn.job && isJobLive(turn.job.state) ? { paused: turn.job.state === "paused", question: turn.job.question ?? "" } : undefined;
  return { q: turn.q, doing: turn.progress || (step ? stepLabel(step.name, step.detail) : "Thinking"), a: turn.a, failed: turn.failed === true, sources: (turn.evidence ?? []).map((e) => e.title), job: live };
}
/** Whether the pointer is on the pill or the box. */
let over = false;
/** The markup of the box as it is on screen, and what it was made from, which is what a press is about. */
let drawn = "";
let shownBox: Box | undefined;
/** The notices that came while the owner was at the box, oldest first. */
let waiting: Notice[] = [];

const fields = () => [...(boxEl?.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>("input, textarea") ?? [])];

/** Whether the owner is at the box, so that it must stay as it is. */
const busy = () => boxed && read && (over || fields().some((f) => f.value !== f.defaultValue));

/** Shows the news that waited until the owner was done with the box. */
function catchUp(): void {
  if (busy()) return;
  waiting = waiting.filter((n) => msLeft(n, Date.now()) !== 0);
  const notice = view.notice ? undefined : (waiting.find((n) => n.expires) ?? waiting[0]);
  waiting = waiting.filter((n) => n !== notice);
  if (notice) dispatch({ kind: "notice", notice });
  else drawBox();
}

function boxNow(): Box {
  const pressed = view.notice && noticeActionLine(view.notice, new Date());
  const running = jobs.filter((j) => j.state === "running").length;
  return boxModel({ notice: view.notice, pressed, needs: barwork.needs(items, asked), page, running, recording: call !== undefined, talk: talkNow() });
}

/** The need drawn now, and until when clicks are ignored because another has just taken its place. */
let shownNeed: string | undefined;
let deafUntil = 0;
/** How long a block that has just changed takes no clicks, so a second click does not answer the next question. */
const DEAF_MS = 400;

/** Writes the box when what it says changed. News waits while the owner is at the box, and `answer` marks what follows from their own press, which does not. */
function drawBox(answer = false): void {
  const now = boxNow();
  const html = boxEl ? boxHtml(now) : "";
  if (boxEl && html !== drawn && (answer || !busy())) {
    const old = fields();
    shownBox = now;
    const active = old.find((f) => f === document.activeElement)?.tagName;
    boxEl.innerHTML = drawn = html;
    const need = boxEl.querySelector<HTMLElement>(".need")?.dataset.need;
    if (need && shownNeed && need !== shownNeed) deafUntil = Date.now() + DEAF_MS;
    for (const field of fields()) {
      const before = old.find((f) => f.tagName === field.tagName);
      // A reply belongs to its own question; the line for June stays.
      // A draft keeps only what the owner changed, so a newer one from June shows.
      if (before && (field.tagName === "INPUT" || (need === shownNeed && before.value !== before.defaultValue))) field.value = before.value;
      if (field.tagName === active) field.focus();
    }
    shownNeed = need;
  }
  if (boxEl) fitDraft(boxEl);
  showBar();
}

/** Takes the newest question off the work list. */
function workChanged(headline: { ask: barwork.Ask | null }): void {
  asked = headline.ask ?? undefined;
  drawBox();
  if (boxed) void syncPage();
}

/** Reads June's page about the work list. */
async function syncPage(): Promise<void> {
  const list = await workList();
  if (!list) return;
  page = list.page ?? null;
  items = list.items;
  drawBox();
}

/** Reads the work list, for a bar that has only just started listening. */
async function syncWork(): Promise<void> {
  const list = await workList();
  if (!list) return;
  jobs = barwork.jobsOn(list.items);
  page = list.page ?? null;
  items = list.items;
  workChanged(list.headline);
  read = true;
}

/** Set by the shell wiring. */
let releaseKeyboard: () => void = () => {};

/** Says that a press did not take, after drawing the box again from fresh data. */
async function tryAgain(line: string): Promise<void> {
  await syncPage();
  drawn = "";
  drawBox(true);
  boxEl?.insertAdjacentHTML("beforeend", `<p class="quiet nf">${line}</p>`);
}

/** Sends a drafted reply, or decides on a chat. */
async function pressDraft(need: barwork.Need, act: string, text: string): Promise<void> {
  // Send takes the stored reply only, so changed text is stored first. What the daemon stored differently is shown and waits for another press.
  const stored = act !== "send" || text === need.draft ? text : await draftPress(need.id, "reply", text);
  if (stored !== undefined && stored !== text) {
    const field = boxEl?.querySelector("textarea");
    if (field) field.defaultValue = field.value;
    return tryAgain("It goes out on one line. Read it once more, then press Send.");
  }
  if (stored !== undefined && (await draftPress(need.id, act as "send" | "yes" | "no", act === "send" ? text : "")) !== undefined) return closeAsk(need);
  await tryAgain("Could not do that. It may have changed.");
}

/** Sends an answer to the job that asked, and closes the question once the daemon has it. */
async function answerAsk(ask: barwork.Ask | undefined, text: string): Promise<boolean> {
  if (!ask || !(await jobAnswer(barwork.jobOf(ask), text, ask.question))) return false;
  closeAsk(ask);
  return true;
}

function closeAsk(ask = asked): void {
  if (ask) barwork.close(ask);
  drawBox(true);
}

/** The view before anything has been asked: one placeholder matter, no context chip. Input: none. Output: the view. */
function emptyView(): View {
  return {
    matters: [placeholderMatter()],
    current: 0,
    evidenceOpen: false,
    input: "",
    state: "empty",
    contextChip: "",
    contextText: "",
    dictating: false,
    hint: "",
    voice: "",
    voiceState: "idle",
  };
}

/** Whether the local daemon answered the last health probe; decides if a question goes to it. Refreshed by connect() at start and every time the window is shown. */
let daemonUp = false;
let eventsStarted = false;

/** The daemon's id for the question this window asked. The /events stream carries every client's ask — the CLI and the main app window included — and each event names the ask it belongs to, so this is what tells one apart from another. Undefined until the POST /ask reply lands. */
let askId: string | undefined;

/** The daemon's id for the computer-use job this window started with "do:", the same way askId tracks an ask's. Undefined until the POST /act reply lands, and again once the job is done — a fresh "do:" always starts a fresh job, never answers a stale one. */
let jobId: string | undefined;

/** How many probes in a row have gone unanswered. The probe gives the daemon 500ms (see probe in daemon.ts), and a daemon mid-whisper-decode or mid-AT-SPI-read can miss that and still be there, so one miss is not enough to call it gone: the last known-good answer stands until a second miss in a row. */
let probeMisses = 0;

/** Whether the daemon counts as up after this probe. Input: what the probe answered. Output: true while it is up, false once it has missed twice in a row; a single miss leaves the last answer standing, so a busy daemon does not turn the card to "Not connected" and send the next question to the offline sentence instead. */
function daemonUpAfter(probed: boolean): boolean {
  if (probed) {
    probeMisses = 0;
    return true;
  }
  probeMisses++;
  return probeMisses >= 2 ? false : daemonUp;
}

/** Applies one event off the daemon's stream. */
function onDaemonEvent(ev: DaemonEvent): void {
  // June speaking first, which is nobody's answer and belongs to no session: taken before every filter below, all of which are about matching an event to something this window asked for.
  if (ev.type === "notice" && ev.notice) {
    if (ev.notice.action) waiting = waiting.filter((n) => nameOf(n) !== nameOf(ev.notice!));
    // One that asks for an answer in time is shown at once, and nothing takes its place. The card it covers comes back after it.
    if (!ev.notice.action && (view.notice?.expires || (busy() && !ev.notice.expires))) waiting.push(ev.notice);
    else {
      if (ev.notice.expires && !ev.notice.action && view.notice && !view.notice.action) waiting.unshift(view.notice);
      dispatch({ kind: "notice", notice: ev.notice });
    }
    return;
  }
  if (ev.type === "code") {
    const job = JSON.parse(ev.detail ?? "{}");
    jobs = barwork.jobMoved(jobs, job);
    if (job.state === "failed") finished(true);
    showBar();
    return;
  }
  if (ev.type === "work") {
    const headline = JSON.parse(ev.detail ?? "{}");
    workChanged(headline);
    if (headline.ping && !call && !view.voice) void invoke("chime").catch(() => {});
    return;
  }
  if (ev.type === "recording") {
    void syncCall();
    return;
  }
  // A recording's and a dictation's loudness only move the dots, which read it on their own clock.
  if (ev.type === "level" && ev.id !== view.voice) {
    heard = renderLevelEvent(ev.detail ?? "");
    return;
  }
  // Everything a live voice session hears, says and calls arrives on this same stream under the session's id.
  if (view.voice && ev.id === view.voice) {
    dispatch({ kind: "voiceEvent", ev });
    return;
  }
  // The daemon's silence gate ends a dictation without being asked, and the words come back here rather than on a stop reply.
  if (ev.type === "dictation") {
    // A failed one carries no words, and its text is not words to type.
    if (ev.id === dictateId) {
      if (ev.failed) void voiceTypingState().then((state) => failDictation(voiceTypingLine(state)));
      else finishDictation(ev.text ?? "");
    }
    return;
  }
  // A computer-use job's progress, tagged with its own id rather than an ask's — matched against jobId the same way an ask is matched against askId, and dropped rather than guessed at when it belongs to some other job (or beats the POST /act reply that would have told this window the id to match).
  if (ev.type === "act") {
    if (jobId && ev.id === jobId) dispatch({ kind: "daemonEvent", ev });
    return;
  }
  // Only the answer to the question this window is waiting on is applied: anything that arrives while nothing is pending, or that names a different ask, belongs to another client.
  // ponytail: an event that beats the POST /ask reply is accepted because askId is not known yet; that only picks up the wrong answer if another client asks in the same instant. Have the daemon accept a client-supplied id if that ever matters.
  if (view.state !== "asking") return;
  if (ev.id && askId && ev.id !== askId) return;
  dispatch({ kind: "daemonEvent", ev });
}

/** Re-reads the daemon's token (it changes on every daemon restart), probes it and opens the event stream once. Input: none. Output: nothing; leaves daemonUp set and the view rendered either way. This is everything the hotkey waits on before the window is shown, and the probe is the only call in it with a network round trip — what fills the card in (the context chip, the matters, a live session) runs after the window is up, see hydrate. */
async function connect(): Promise<void> {
  try {
    setToken(await invoke<string>("ipc_token"));
  } catch {
    // Not inside Tauri, or the daemon has not written its token file yet; in the dev server the token can come from the query string instead.
    if (devToken) setToken(devToken);
  }
  daemonUp = daemonUpAfter(await probe());
  if (daemonUp) {
    if (!eventsStarted) {
      eventsStarted = true;
      if (!shellEvents) events(onDaemonEvent);
    }
  }
  render(view);
}

/** Fills the card in from the daemon after the window is already up: the context chip, the matters behind it, and whatever live voice session the daemon is running. Input: none. Output: nothing, and nothing is awaited by the caller — /context reads the focused window through AT-SPI and can take seconds, and the hover must not wait on it (each of the three reads gives up after its own deadline, see readJson in daemon.ts). */
function hydrate(): void {
  if (!daemonUp) return;
  contextRead = loadFromDaemon().catch((e) => console.error("june: context read failed", e));
  void syncCall();
  void syncWork();
  void syncVoice().catch((e) => console.error("june: voice status read failed", e));
}

/** Matches the window to whatever live session the daemon is actually running. Hiding this window does not end a session, and neither does reloading it, so every time the window comes back it joins a session it was not part of, picks up the state that session moved to while nothing was on screen, and drops one that has already ended — by the spoken "stop", or from another window. Input: none. Output: nothing. */
async function syncVoice(): Promise<void> {
  const live = await voiceStatus();
  if (live?.active) {
    if (live.id !== view.voice) {
      dispatch({ kind: "voiceOn", id: live.id });
      clearHintSoon();
    }
    dispatch({
      kind: "voiceEvent",
      ev: { id: live.id, type: "state", text: live.state },
    });
  } else if (live && view.voice) {
    dispatch({ kind: "voiceOff" });
  }
}

/** What the hotkey runs before the window is shown: the probe and the event stream, then the slower reads fired off behind them. Input: none. Output: a promise that settles as soon as the window can be put on screen. */
async function beforeShow(): Promise<void> {
  await connect();
  hydrate();
}

void connect()
  .then(() => {
    hydrate();
    runDevSwitches();
  })
  .catch((e) => console.error("june: first connect failed", e));

/** Runs the dev-only URL switches once the daemon is connected: the queued ?q= questions, a four-second dictation, a live voice session. Input: none. Output: nothing. */
function runDevSwitches(): void {
  askNextDevQuestion();
  if (devDictate) beginDictation();
  if (devVoice) void toggleVoice();
}

/** Asks the next question left in the ?q= list, if any. Input: none. Output: nothing; dispatch calls this again each time an answer lands, so two ?q= values become a question and its follow-up. */
function askNextDevQuestion(): void {
  const q = devQuestions.shift();
  if (!q) return;
  // The dev page asks in the box, as the owner does.
  talking = boxed = true;
  document.body.classList.remove("open");
  document.body.classList.add("boxed");
  cardOpen = false;
  dispatch({ kind: "type", value: q });
  dispatch({ kind: "enter" });
}

/** The context read fired off behind the last show, still in flight, or already settled, or undefined before the first one. A question asked in the first seconds after the hotkey waits on it (see startAsk) so it goes with the screen text rather than without it; nothing else does, and it never rejects. */
let contextRead: Promise<void> | undefined;

/** Refreshes the context chip from the daemon, and the matters list behind it. Nothing on the window draws the matters yet — the user is still deciding what belongs in the empty state — but the reducer keeps them so a later screen can read them without another round trip. Input: none. Output: nothing; leaves the current state alone when a call fails. */
async function loadFromDaemon(): Promise<void> {
  const [ctx, rows] = await Promise.all([context(), matters()]);
  if (ctx) dispatch({ kind: "contextLoaded", ctx });
  if (rows) dispatch({ kind: "mattersLoaded", rows });
}

/** Renders text that is allowed the two emphasis tags an answer or an evidence body may carry. Everything is escaped first and then only <b> and <mark> are put back, so nothing else in model output or in captured screen text can turn into markup. Input: the raw text. Output: HTML safe to assign. */
function rich(s: string): string {
  return esc(s).replace(/&lt;(\/?)(b|mark)&gt;/g, "<$1$2>");
}

/** Whether the input has text or a turn is on screen; the footer, the divider above it, and the roomier input padding all wait for one of those, so the empty state is one calm row: dot, input, chip. Input: the view and its current matter. Output: true once there is more than that one row to show. */
function hasContent(v: View, m: Matter): boolean {
  return v.input.trim() !== "" || m.turns.length > 0;
}

/** Rebuilds the window's whole innerHTML from the current state, resizes the OS window to fit it, and puts the caret back in the input. Input: the view. Output: nothing, the DOM is the output. */
function render(v: View): void {
  const m = v.matters[v.current] ?? placeholderMatter();
  // Every deferred write into the card is dropped here: the elements they were measured against are about to be thrown away, and what they were going to write is in this render already.
  clearDeferredWrites();
  // Whether the input holds the keyboard, and where its caret sits, both read before this rebuild throws that element away. A render can land seconds after the window is shown — the context read answering, see hydrate — and must not pull the user off a fold header or a notice button, nor throw the caret to the end of a line they had gone back into.
  const had = root.querySelector<HTMLInputElement>(".q");
  const keepFocus = had === null || had === document.activeElement;
  const caret = had?.selectionStart ?? null;
  root.innerHTML = cardHtml(v, m);
  root.classList.toggle("bare", !hasContent(v, m));
  // Past its ceiling the thread scrolls inside itself (see threadMaxHeight and --thread-max), and the newest turn is at the bottom of it — but this rebuild has just thrown the old element and its scroll position away, so the freshly built one starts at the top. Pinning it to the bottom is what keeps the answer being written in view.
  const thread = root.querySelector<HTMLElement>(".thread");
  if (thread) thread.scrollTop = thread.scrollHeight;
  renderNotice(v);
  animateDots(root, levels);
  fit();

  const input = root.querySelector<HTMLInputElement>(".q");
  if (input) {
    if (keepFocus) {
      // preventScroll: focusing on every render must not jerk a long answer out of view.
      input.focus({ preventScroll: true });
      const at = caret ?? input.value.length;
      input.setSelectionRange(at, at);
    }
    input.addEventListener("input", () => {
      // A full render on every keystroke would move the caret and resize the window each time (see dispatch below), but the footer appearing the moment text shows up needs no re-render, just this class flip; fitWindow no-ops unless the height actually changed.
      root.classList.toggle(
        "bare",
        input.value.trim() === "" && m.turns.length === 0,
      );
      fit();
      dispatch({ kind: "type", value: input.value });
    });
    input.addEventListener("keydown", onInputKeydown);
  }
  bindFold(root.querySelector(".evd .h"), v.evidenceOpen, () =>
    dispatch({ kind: "toggleEvidence" }),
  );
  bindFold(root.querySelector(".stepsum"), v.stepsOpen === true, () =>
    dispatch({ kind: "toggleSteps" }),
  );
  root.querySelector(".job-stop")?.addEventListener("click", () => {
    const job = currentJobView();
    if (job) void jobStop(job.id);
  });
  root.querySelector(".job-pauseresume")?.addEventListener("click", () => {
    const job = currentJobView();
    if (job) void actPauseResume(job.id, job.state !== "paused");
  });
  root
    .querySelector(".vs-stop")
    ?.addEventListener("click", () => void toggleVoice());
}

/** Resizes the OS window to the card that was just drawn, without anyone waiting on it. Input: none. Output: nothing; a window call that fails is logged rather than left as an unhandled rejection, which is all a page with no window to resize can do about it. */
function fit(): void {
  void fitWindow().catch((e) => console.error("june: resizing the window failed", e));
}

/** Makes one of the card's two fold-out headers — the evidence line and the collapsed step summary — a control rather than a div with a click handler: reachable by Tab, operable with Enter and Space, and announced with whether it is open. Input: the header element (or null when the card has none), whether its fold is open, and what to run when it is pressed. Output: nothing. */
function bindFold(el: Element | null, open: boolean, toggle: () => void): void {
  if (!(el instanceof HTMLElement)) return;
  el.setAttribute("role", "button");
  el.tabIndex = 0;
  el.setAttribute("aria-expanded", String(open));
  el.addEventListener("click", toggle);
  el.addEventListener("keydown", (e) => {
    if (e.key !== "Enter" && e.key !== " ") return;
    e.preventDefault();
    toggle();
  });
}

/** The two writes this window defers into a card it may no longer be looking at: the 150ms half of a label's cross-fade (see crossFadeText) and the render that lands after a finished turn's step list has shrunk (see collapseStepsThenRender). Cleared whenever the card is rebuilt or the window is hidden, so neither can write into markup that has since been thrown away. */
let fadeTimer: ReturnType<typeof setTimeout> | undefined;
let collapseTimer: ReturnType<typeof setTimeout> | undefined;
function clearDeferredWrites(): void {
  clearTimeout(fadeTimer);
  fadeTimer = undefined;
  clearTimeout(collapseTimer);
  collapseTimer = undefined;
}

/** The notice drawn into the bubble right now, so an unrelated render — a tool event landing while the notice is up — leaves it alone instead of rewriting its markup and replaying its entrance. The reducer builds a new view object for every event but only replaces the notice itself when the notice changes, so identity is what says whether anything has to be redrawn. */
let drawnNotice: Notice | undefined;

/** Redraws the box and the pill when the notice changes. */
function renderNotice(v: View): void {
  if (v.notice === drawnNotice) return;
  drawnNotice = v.notice;
  drawBox(true);
  if (!v.notice && waiting.length > 0) queueMicrotask(catchUp);
}

/** How long a question has left, in milliseconds. Input: the notice and the current moment. Output: the milliseconds remaining, or undefined for a notice with no answer window at all. Never negative — a bar given a negative duration never animates and would sit there full. */
function msLeft(n: Notice, now: number): number | undefined {
  const at = Date.parse(n.expires ?? "");
  if (Number.isNaN(at)) return undefined;
  return Math.max(0, at - now);
}

/** Sends one of the card's buttons to the daemon's notice route, the same one the desktop banner's buttons and the app window's rail line use. The card is still up while this runs (see the noticeAct case in state.ts), so a refusal has somewhere to be said: the daemon answers 500 when it could not write the snooze or the done (see internal/ipc/notices.go), and a press that goes nowhere must not look like it took. Input: the notice and the button pressed ("done", "hour", "evening" or "tomorrow"). Output: nothing; the daemon's own follow-up "notice" event is what replaces the card with its one-line confirmation when the press did take. */
function actOnNotice(n: Notice, act: string): void {
  void post(`/notices/${encodeURIComponent(n.kind)}/${encodeURIComponent(n.id || "-")}/action`, { title: n.title, body: n.body, action: act }).then((r) => {
    if (!r?.ok) noticeFailed();
  });
}

/** Says in the box that a notice's button did not take. */
function noticeFailed(): void {
  if (!boxEl?.querySelector(".nf"))
    boxEl?.insertAdjacentHTML("beforeend", `<p class="quiet nf">Could not do that</p>`);
}

/** How long a notice stays up (NOTICE_MS). Input: the view. Output: nothing; the timer is cleared and started again from the top whenever the notice itself changes, and left cleared while the pointer is over the card, which is what pauses it — the card then gets its full six seconds again when the pointer leaves. The card is asked directly whether the pointer is on it rather than only reading noticeHeld, because a notice landing under a pointer that is already there fires no pointerenter of its own, so the flag would say the card is free while the user is reading it (a tick can post five notices in a row; see maybeTaskNotices in internal/proactive/notify.go). */
let noticeTimer: ReturnType<typeof setTimeout> | undefined;
function armNotice(v: View): void {
  clearTimeout(noticeTimer);
  noticeTimer = undefined;
  // A notice waits for the end of a call.
  if (!v.notice || call) return;
  // A question's card lives exactly as long as its answer window, and the pointer does not pause it: the daemon's goroutine gives up on its own clock whatever the pointer is doing, and a card held open past that is a button that answers "Could not do that". The bar under it empties over the same span, so nothing here has to tick.
  const left = msLeft(v.notice, Date.now());
  if (left !== undefined) {
    noticeTimer = setTimeout(() => dispatch({ kind: "noticeGone" }), left);
    return;
  }
  if (v.noticeHeld || boxEl?.matches(":hover")) return;
  noticeTimer = setTimeout(() => dispatch({ kind: "noticeGone" }), NOTICE_MS);
}

/** Opens the main app window at what the clicked notice was about. The window is opened through the daemon, which broadcasts the instruction the Rust side acts on (see internal/ipc/window.go), and the screen and row are left in the localStorage both windows share, under a key beside the theme and the hover position, for the app window to read when it opens. Input: the notice's place ("tasks", "days") and row id, either of which may be empty when the notice pointed at nothing in particular. Output: nothing; a daemon that cannot be reached simply leaves the window shut. */
function openNotice(place: string, id: string): void {
  try {
    localStorage.setItem(OPEN_AT_KEY, JSON.stringify({ place, id }));
  } catch {
    /* storage blocked */
  }
  // A daemon that cannot be reached leaves nothing to open the window.
  void post("/window?action=open");
}

/** Ticks the live step list's elapsed-seconds numbers up and advances its braille working grid while an ask is running; nothing else re-renders on its own between daemon events, so a slow tool call would otherwise sit on a stale number and a frozen grid until the next one arrives. It runs ten times a second because that is the rate the grid needs to read as motion; the seconds numbers, which only ever changed once a second, cost nothing extra for being written more often. Input: none. Output: nothing. */
const STEP_TICK_MS = 40;
let stepTicker: ReturnType<typeof setInterval> | undefined;
function startStepTicker(): void {
  stopStepTicker();
  stepTicker = setInterval(tickSteps, STEP_TICK_MS);
}
function stopStepTicker(): void {
  clearInterval(stepTicker);
  stepTicker = undefined;
}

/** The live transcript under the voice-mode grid: the last thing the user said and the last thing June said, one line each. Both come straight off the current matter's last turn — a live session's "heard" and "said" events already fold into a turn's q and a the same way a typed question and its answer do (see the voiceEvent case in state.ts) — so there is nothing new to store here, only to read. Input: the matter the session's turns are landing in. Output: the two lines' HTML, either one left out while it has nothing yet, or "" while neither does. */
function voiceTranscriptHtml(m: Matter): string {
  const last = m.turns[m.turns.length - 1];
  const you = last?.q ? `<div class="vs-you">${esc(last.q)}</div>` : "";
  const june = last?.a ? `<div class="vs-june">${esc(last.a)}</div>` : "";
  return you || june ? `<div class="vs-transcript">${you}${june}</div>` : "";
}

/** The stop control's icon: a filled square, the universal "stop" glyph a recorder uses in place of its round record dot. Input: none. Output: the svg's HTML. */
function voiceStopIcon(): string {
  return `<svg viewBox="0 0 16 16" width="12" height="12"><rect x="3" y="3" width="10" height="10" rx="1.5"/></svg>`;
}

/** The whole card while a live voice session runs, replacing the input and the thread entirely — the way Gemini Live and ChatGPT's own voice mode take over the screen instead of sharing it with the composer. The dot wave sits centred as the surface's centrepiece; the state word and transcript above and below it read off the same view and matter the resting card would; the state word is bare, because the wave already says June is there; the stop control ends the session the same way Shift+Space does (see the click handler in render()). Input: the view and the matter the session's turns are landing in. Output: the surface's HTML. */
function voiceSurfaceHtml(v: View, m: Matter): string {
  return `
    <div class="voicebox">
      <div class="vs-state">${esc(voiceStateWord(v.voiceState))}</div>
      <canvas data-dots="${v.voiceState === "speaking" ? "speak" : "listen"}" aria-hidden="true"></canvas>
      ${voiceTranscriptHtml(m)}
      <div class="vs-ctl">
        <button type="button" class="vs-stop" aria-label="Stop voice">${voiceStopIcon()}</button>
        <span class="vs-hint">Shift+Space</span>
      </div>
    </div>
  `;
}

/** The words shown after the shortcuts in the input's placeholder used to be the only way a user with the input empty and nothing running learned that Space and Shift+Space did anything at all. They now live permanently beside the input instead, in the same slot the window's context chip uses once the daemon reports one, at DESIGN.md's text-micro (11px/1.3/500/+0.02em) rather than the chip's own size, so they read as a quiet legend rather than a second copy of what the chip says. */
const HINT_TEXT = "⎵ dictate · ⇧⎵ voice";

/** What the input's placeholder actually renders. Same as state.ts's placeholder(v), except at rest, where the full RESTING_PLACEHOLDER sentence (which used to carry the two shortcut hints inline) shortens to "Ask June" now that the hints live beside the input instead (see HINT_TEXT and cardHtml). Input: the view. Output: the placeholder text to render. */
function displayPlaceholder(v: View): string {
  const p = placeholder(v);
  return p === RESTING_PLACEHOLDER ? "Ask June" : p;
}

/** The whole card: the input line, the thread of what has been asked so far — or, for the whole length of a live voice session, the voice-mode surface instead (see voiceSurfaceHtml). The input carries a fixed aria-label rather than leaning on its placeholder for a name: the placeholder is also this window's status line ("Listening…", "Live voice on"), so it changes under a user who is part way through typing, and a control whose name moves has no name. Input: the view and the matter the turns belong to. Output: the card's HTML. */
function cardHtml(v: View, m: Matter): string {
  if (v.voice) return voiceSurfaceHtml(v, m);
  // June's face sits where a status dot used to: the same states, told apart by a face rather than by a colour nobody can name. When the daemon is down the words "Not connected" take its place in the "something wrong" colour, since a sleeping face alone would read as idle. A state with several faces alternates on re-render, which the level and state events drive often enough while anything is happening.
  const status = daemonUp
    ? `<span class="face" role="img" title="${esc(dotLabel(v, daemonUp))}" aria-label="${esc(dotLabel(v, daemonUp))}">${esc(face(faceState(v, daemonUp), Math.floor(Date.now() / FACE_TICK_MS)))}</span>`
    : `<span role="status" style="flex:none;color:var(--bad);font:400 12px/1.4 var(--body);">${esc(dotLabel(v, daemonUp))}</span>`;
  // Permanent, not just while resting: the chip shows the window's own context once the daemon reports one, and the shortcut hints otherwise — never both, since there is only room for one aside next to the input.
  const ctx = v.contextChip
    ? `<span class="ctx">${esc(v.contextChip)}</span>`
    : `<span class="ctx" style="font:500 11px/1.3 var(--body);letter-spacing:.02em;color:var(--mute);">${HINT_TEXT}</span>`;

  return `
    <div class="in${v.dictating ? " holding" : ""}">
      ${status}
      <input class="q" value="${esc(v.input)}" aria-label="Ask June" placeholder="${esc(displayPlaceholder(v))}" />
      <canvas data-dots="listen" aria-hidden="true"></canvas>
      ${ctx}
    </div>
    ${threadHtml(v, m)}
  `;
}

/** The check or cross a finished step's mark draws itself with (see the "draw" keyframe in styles.css) — an SVG stroke rather than a character so it can animate stroke-dashoffset instead of just popping in. Input: which one. Output: the svg's HTML; its colour comes from .step-mark's CSS via currentColor, the same way the old plain "✓"/"✕" text did. */
function markSvg(kind: "ok" | "err"): string {
  const d = kind === "ok" ? "M3 8.5L6.5 12L13 4" : "M4 4L12 12M12 4L4 12";
  return `<svg class="mark-svg" viewBox="0 0 16 16" width="12" height="12"><path d="${d}"/></svg>`;
}

/** One row of the live step list: an icon by tool kind (breathing while the step runs), the plain-English label (shimmering while it runs), a check or cross that draws itself once it finishes, and how many seconds it has run — ticked live for a step still running (see startStepTicker), fixed once it finishes. A failed step also gets the daemon's error text under it, since that is the one row an "June stopped" answer alone does not explain. Input: the step and the current time. Output: the row's HTML (plus its error line, if any). */
function stepRowHtml(s: ToolStep, now: number): string {
  const seconds = stepSeconds(s, now);
  const cls = s.error ? "err" : s.finishedAt !== undefined ? "ok" : "run";
  const mark = cls === "run" ? "" : markSvg(cls);
  return `<div class="step ${cls}">
      <span class="step-ic ${stepIconKind(s.name)}"></span>
      <span class="step-label">${esc(stepLabel(s.name, s.detail))}</span>
      <span class="step-mark">${mark}</span>
      <span class="step-time">${seconds > 0 ? seconds.toFixed(1) + "s" : ""}</span>
    </div>${s.error ? `<div class="step-err">${esc(s.error)}</div>` : ""}`;
}

/** How many braille cells wide the live row's working grid is drawn. */
const WORKING_CELLS = 24;

/** What the live row shows before the first tool call starts, and what it falls back to between one tool call finishing and the next starting: one row of the same braille dot grid live voice draws, which is June's single signature for "listening or working". It replaces the words that used to sit here. Input: none, reads the clock. Output: the row's characters — a fixed first frame under reduced motion, since nothing repaints it there. */
function workingGridText(): string {
  return workingRow(WORKING_CELLS, reduce ? 0 : Date.now());
}

/** The placeholder row shown before any tool call has started. Same four children a real step's row has — icon, mark, time, all empty — as stepRowHtml, not the bare icon-and-label pair this used to be: that structural parity is what lets the live row survive the change from this placeholder to the first real step in place (see patchLiveSteps) instead of being swapped for a differently-shaped element, which was one more place the shimmer used to restart. The label carries the "work" class while it holds the grid, which is what turns the shimmer off for it in styles.css. Input: none. Output: the row's HTML. */
function gridRowHtml(): string {
  return `<div class="step run"><span class="step-ic"></span><span class="step-label work">${workingGridText()}</span><span class="step-mark"></span><span class="step-time"></span></div>`;
}

/** The live step list shown in place of an answer while an ask is still running. A row of the braille dot grid stands in until the first tool call arrives, so the daemon's own "Checking." status text is never what the user sees — that hardcoded, unchanging line was the entire complaint this replaces. Only ever builds the list from scratch, for the first render of a turn; every event after that patches this same markup in place instead (see patchLiveSteps), which is what keeps the running row's animations from restarting on every tool call. Input: the turn's steps so far. Output: the list's HTML. */
function stepsHtml(steps: ToolStep[]): string {
  if (steps.length === 0)
    return `<div class="steps" data-made="0">${gridRowHtml()}</div>`;
  const now = Date.now();
  const shown = steps.slice(-STEP_ROWS);
  return `<div class="steps" data-made="${steps.length}">${moreRowHtml(steps.length - shown.length)}${shown.map((s) => stepRowHtml(s, now)).join("")}</div>`;
}

/** How many step rows the card keeps while a task is running: one, the step happening now. A screen task calls the same few tools over and over — look, see, look, see — and a row for every one of them filled the card and pushed everything else off it, so a running task says what it is doing in a single line with the rest counted above it. The whole list is still there once the task has finished, folded behind its "N steps" line. */
const STEP_ROWS = 1;

/** The one line standing in for the steps the card is no longer showing. Input: how many were folded away. Output: the line's HTML, or "" when none were. */
function moreRowHtml(hidden: number): string {
  return hidden > 0 ? `<div class="step-more">${hidden} earlier step${hidden === 1 ? "" : "s"}</div>` : "";
}

/** Drops the oldest rows once the list is longer than STEP_ROWS and keeps the folded-away count on the line above them. Input: the list element. Output: nothing; the live row is never removed, so the animation running on it is untouched. */
function trimStepRows(wrap: HTMLElement): void {
  let more = wrap.firstElementChild?.classList.contains("step-more") ? (wrap.firstElementChild as HTMLElement) : null;
  let hidden = more ? parseInt(more.textContent ?? "0", 10) || 0 : 0;
  // A step that failed writes a second element after its row, so rows are counted rather than children.
  const rows = () => wrap.querySelectorAll(":scope > .step");
  while (rows().length > STEP_ROWS) {
    const oldest = rows()[0];
    // The error line a failed step wrote sits right after it and goes with it.
    const err = oldest.nextElementSibling;
    if (err?.classList.contains("step-err")) err.remove();
    oldest.remove();
    hidden++;
  }
  if (hidden === 0) return;
  if (!more) {
    more = document.createElement("div");
    more.className = "step-more";
    wrap.insertBefore(more, wrap.firstChild);
  }
  more.textContent = `${hidden} earlier step${hidden === 1 ? "" : "s"}`;
}

/** Fades one animated element's contents out and back in instead of swapping the element itself, so a CSS animation running on it (the live row's shimmer, its icon's breathe) keeps running through the change instead of restarting the way replacing the element with a fresh one would. Input: the element and its next inner HTML. Output: nothing; skipped under reduced motion, where every other animation on the card is already cut. */
function crossFadeText(el: HTMLElement, html: string): void {
  if (reduce) {
    el.innerHTML = html;
    return;
  }
  el.style.opacity = "0";
  clearTimeout(fadeTimer);
  fadeTimer = setTimeout(() => {
    fadeTimer = undefined;
    el.innerHTML = html;
    el.style.opacity = "1";
  }, 150);
}

/** Updates the one live step row in place: the icon's kind and the label's text (cross-faded, see crossFadeText), and only when either actually changed — a "status" event that leaves the running step exactly as it was must touch nothing, or it would blank the ticking elapsed-time number for no reason (see tickSteps) and cross-fade text that never changed. With no step running the label holds the braille grid instead, which repaints from the clock ten times a second (see tickSteps) and so is rewritten rather than cross-faded: a fade on every frame would be a flicker, not a transition. Input: the row element, kept alive across the whole turn by patchLiveSteps, and the step it should now show, or undefined for the grid before the first tool call or between one finishing and the next starting. Output: nothing. */
function updateLiveRow(row: HTMLElement, s: ToolStep | undefined): void {
  const iconEl = row.querySelector<HTMLElement>(".step-ic");
  const labelEl = row.querySelector<HTMLElement>(".step-label");
  if (!iconEl || !labelEl) return;
  const timeEl = row.querySelector<HTMLElement>(".step-time");
  if (!s) {
    if (!labelEl.classList.contains("work")) {
      iconEl.className = "step-ic";
      labelEl.classList.add("work");
      if (timeEl) timeEl.textContent = "";
    }
    labelEl.textContent = workingGridText();
    return;
  }
  const html = esc(stepLabel(s.name, s.detail));
  if (!labelEl.classList.contains("work") && labelEl.innerHTML === html) return;
  labelEl.classList.remove("work");
  iconEl.className = `step-ic ${stepIconKind(s.name)}`;
  if (timeEl) timeEl.textContent = "";
  crossFadeText(labelEl, html);
}

/** Applies a "tool" or "status" daemon event to the live step list without the full-card rebuild render() does: every step that has now finished is appended as its own row, once, and the one row still running is updated in place (see updateLiveRow) instead of recreated. Recreating it on every tool call — and once a second besides, from the elapsed-time ticker — was what actually restarted the shimmer and breathe animations; the reported "stuttering" was that restart, not anything about the animations themselves. Input: the view, already patched by the reducer. Output: whether the patch applied; false when there is no live row on screen yet to patch (the very first render of a turn), which tells the caller to fall back to the ordinary render(). */
function patchLiveSteps(v: View): boolean {
  const wrap = root.querySelector<HTMLElement>(".steps");
  const row = wrap?.lastElementChild as HTMLElement | null;
  if (!wrap || !row || !row.classList.contains("run")) return false;
  const turns = v.matters[v.current]?.turns ?? [];
  const steps = turns[turns.length - 1]?.steps ?? [];
  const now = Date.now();
  const last = steps[steps.length - 1];
  // The index of the step still running, or steps.length when none is (the gap between one finishing and the next starting).
  const openIdx =
    last && last.finishedAt === undefined ? steps.length - 1 : steps.length;
  // Every already-finished step not yet its own row gets appended now, in the order they ran, just before the live row. How many have been drawn is kept on the list itself rather than counted from its children, because trimStepRows removes the oldest rows and a failed step writes two elements for one step.
  const made = parseInt(wrap.dataset.made ?? "0", 10) || 0;
  for (let i = made; i < openIdx; i++) {
    const tmp = document.createElement("template");
    tmp.innerHTML = stepRowHtml(steps[i], now);
    while (tmp.content.firstChild)
      wrap.insertBefore(tmp.content.firstChild, row);
  }
  wrap.dataset.made = String(Math.max(made, openIdx));
  trimStepRows(wrap);
  updateLiveRow(row, openIdx < steps.length ? steps[openIdx] : undefined);
  fit();
  return true;
}

/** Ticks the running step's own elapsed-seconds number without touching anything else — what startStepTicker calls once a second instead of the full render() it used to, which tore the whole steps list down and rebuilt it every second an ask ran, restarting its shimmer and breathe animations on a one-second loop regardless of whether any tool call had actually happened. Input: none, reads the live DOM and the view. Output: nothing; does nothing once the running step has finished (the gap before the next one starts, or the turn's last step already done) rather than show a stale number. */
function tickSteps(): void {
  // An ask, and a computer-use job even more so, runs for minutes; none of what this draws is on screen while the window is hidden, so the ten wakeups a second do no work until it comes back.
  if (document.hidden) return;
  const turns = view.matters[view.current]?.turns ?? [];
  const last = turns[turns.length - 1];

  // The braille row standing in while no tool call is running is drawn from the clock, so this is the only thing that moves it; under reduced motion it stays on the frame it was built with.
  if (!reduce) {
    const gridEl = root.querySelector<HTMLElement>(
      ".steps .step.run .step-label.work",
    );
    if (gridEl) gridEl.textContent = workingGridText();
  }

  // A live job's title line carries its own running seconds, next to the goal — ticked here in place for the same reason a step's own time is: rebuilding the row on every tick would restart its animations.
  if (last?.job && isJobLive(last.job.state)) {
    const elapsedEl = root.querySelector<HTMLElement>(".qq .elapsed");
    if (elapsedEl)
      elapsedEl.textContent = ` · ${Math.floor((Date.now() - last.job.startedAt) / 1000)}s`;
  }

  const timeEl = root.querySelector<HTMLElement>(".steps .step.run .step-time");
  if (!timeEl) return;
  const steps = last?.steps ?? [];
  const s = steps[steps.length - 1];
  if (!s || s.finishedAt !== undefined) return;
  const seconds = stepSeconds(s, Date.now());
  timeEl.textContent = seconds > 0 ? seconds.toFixed(1) + "s" : "";
}

/** The one-line summary a finished turn's step list collapses to ("4 steps · 6.2 s"), click to expand back into the full list (see toggleSteps). Input: the view (for stepsOpen's arrow) and the turn's steps. Output: the line's HTML. Only called once stepsSummaryLine has something to say. */
function stepsSummaryHtml(v: View, steps: ToolStep[]): string {
  return `<div class="stepsum">${esc(stepsSummaryLine(steps))}<span class="tw">${v.stepsOpen ? "⇧ hide" : "⇩ show"}</span></div>`;
}

/** The job on the turn on screen, if there is one. Input: none, reads the module's own view. Output: the job, or undefined. Used by the control buttons' click handlers, which are bound once per render and so cannot close over the turn a later render replaces. */
function currentJobView(): JobMeta | undefined {
  const turns = view.matters[view.current]?.turns ?? [];
  return turns[turns.length - 1]?.job;
}

/** The title line above a turn's steps: the question for an ask, or, for a job, the goal plus its running seconds (ticked in place by tickSteps, same as a step's own time) and, for one Escape away from being stopped, the confirmation prompt. Input: the view (for confirmStopJob) and the turn. Output: the line's HTML. */
function qqHtml(v: View, last: Matter["turns"][number]): string {
  if (!last.job) return `<div class="qq">${esc(last.q)}</div>`;
  const elapsed = Math.floor((Date.now() - last.job.startedAt) / 1000);
  const confirm = v.confirmStopJob
    ? `<span class="confirm"> — esc again to stop</span>`
    : "";
  return `<div class="qq">${esc(last.q)}<span class="elapsed"> · ${elapsed}s</span>${confirm}</div>`;
}

/** The Stop and Pause/Resume controls on a live job's card, the second one label alone deciding which of the two it means. Input: the job (for its state, which says whether the second button reads Pause or Resume). Output: the controls' HTML. The click handlers below read the job fresh off the view rather than close over this one, since a render between the click and here would leave them holding a stale copy. */
function jobControlsHtml(job: JobMeta): string {
  const paused = job.state === "paused";
  return `<div class="jobctl"><button type="button" class="job-stop">Stop</button><button type="button" class="job-pauseresume">${paused ? "Resume" : "Pause"}</button></div>`;
}

/** The one question a stuck job is waiting on, shown as the current row under its steps — in the same big type an answer reads at, since it is the one thing on the card asking for a reply right now. The composer underneath it is already focused (render() focuses the input on every render), and Enter there posts the reply to /jobs/{id}/answer instead of asking something new (see the submit case in state.ts). Input: the job. Output: the row's HTML, or "" when nothing is asked right now. */
function jobQuestionHtml(job: JobMeta): string {
  if (!job.question) return "";
  return `<div class="jobq">${esc(job.question)}</div>`;
}

/** The quiet rule between two conversations in the thread, drawn just above the turn at index i when state.ts's conversationSeparator says one lapsed and the next began there. Input: the matter's turns and the index about to be drawn. Output: the rule's HTML, or "" when no break belongs above that turn. */
function conversationSepHtml(turns: Matter["turns"], i: number): string {
  const label = conversationSeparator(turns, i);
  return label ? `<div class="conv-sep">${esc(label)}</div>` : "";
}

/** The thread under the input line: only the newest turn — its question in grey, the live step list or its collapsed summary, the answer in big type, and the evidence fold-out. Older turns stay in the matter's own state and in the full window; the hover floods the screen if it renders the whole back-and-forth, so it shows just what is happening now. Input: the view and the matter. Output: the thread's HTML, or "" when nothing has been asked. */
function threadHtml(v: View, m: Matter): string {
  const last = m.turns[m.turns.length - 1];
  if (!last) return "";

  const evidence = last.evidence ?? [];
  const steps = last.steps ?? [];
  // The "answer" event lands a beat before "done" flips the state, so a turn can be mid-transition with an answer already in hand but state still "asking" — last.a, not v.state alone, is what decides whether the step list is still the live one or something to collapse.
  const stillAsking = v.state === "asking" && !last.a;

  const stepsBlock = stillAsking
    ? stepsHtml(steps)
    : steps.length === 0
      ? ""
      : stepsCollapsed(steps, v.stepsOpen)
        ? stepsSummaryHtml(v, steps)
        : stepsHtml(steps);

  return `<div class="thread">
      ${conversationSepHtml(m.turns, m.turns.length - 1)}
      ${qqHtml(v, last)}
      ${last.job && isJobLive(last.job.state) ? jobControlsHtml(last.job) : ""}
      ${stepsBlock}
      ${last.job ? jobQuestionHtml(last.job) : ""}
      ${stillAsking ? "" : `<div class="a">${last.a ? markdown(last.a) : ""}</div>`}
      ${last.job?.spend ? `<div class="spend">${esc(costLine(last.job.spend))}</div>` : ""}
      ${
        evidence.length > 0
          ? `<div class="evd">
              <div class="h">read <b>${esc(evidence[0].title)}</b>${metaSuffix(evidence[0])}${evidence.length > 1 ? ` +${evidence.length - 1} more` : ""}<span class="tw">${v.evidenceOpen ? "⇧ hide" : "⇩ show"}</span></div>
              ${v.evidenceOpen ? `<div class="items">${evidence.map(evidenceBlock).join("")}</div>` : ""}
            </div>`
          : detailHtml(v, last)
      }
    </div>`;
}

/** The fold under a failed ask, holding the whole of a message the answer slot only took one line of (see state.errorLine). It is the same fold-out an answer's sources use, which means the same look and, more to the point, the same 300px scrolling body: a provider's error has no size limit, and nothing it sends can grow the window past the screen from in there. Input: the view and the turn on screen. Output: the fold's HTML, or "" when the turn kept nothing back. */
function detailHtml(v: View, last: Matter["turns"][number]): string {
  if (!last.detail) return "";
  return `<div class="evd">
      <div class="h">the whole message<span class="tw">${v.evidenceOpen ? "⇧ hide" : "⇩ show"}</span></div>
      ${v.evidenceOpen ? `<div class="items"><div class="body">${esc(last.detail)}</div></div>` : ""}
    </div>`;
}

/** The part of an evidence line that follows its title, already escaped and with its leading separator, or "" when the meta says nothing the title has not. Input: the item. Output: the HTML fragment. */
function metaSuffix(e: { title: string; meta: string }): string {
  const parts = sourceMeta(e.title, e.meta);
  return parts.length > 0 ? ` · ${esc(parts.join(" · "))}` : "";
}

/** Renders one evidence item as its own block: title, meta and body. Input: an Evidence entry. Output: the block's HTML. */
function evidenceBlock(e: {
  title: string;
  meta: string;
  body?: string;
}): string {
  return `<div class="body"><div class="im"><b>${esc(e.title)}</b>${metaSuffix(e)}</div>${rich(e.body ?? "")}</div>`;
}

/** Applies an event to the pure state, re-renders, and carries out any effect it returns. Typing is the one event that skips the re-render, because the input element already holds the new value and rebuilding it on every keystroke would move the caret and resize the OS window each time. A "tool" or "status" event that leaves the ask still running patches the live step list in place instead (see patchLiveSteps), which is what keeps its shimmer and breathe animations from restarting on every single tool call. Input: the event. Output: nothing. */
export function dispatch(event: Parameters<typeof step>[1]): void {
  const before = view.state;
  const wasAsking = before === "asking";
  const result = step(view, event);
  view = result.view;
  // The moment an ask finishes gets its own render below (see collapseStepsThenRender), timed to land after the 200ms shrink instead of snapping the step list down immediately.
  const justFinished = wasAsking && view.state !== "asking";
  const stillRunning =
    event.kind === "daemonEvent" &&
    (event.ev.type === "tool" || event.ev.type === "status") &&
    wasAsking &&
    view.state === "asking";
  const patched = stillRunning && patchLiveSteps(view);
  // A "level" tick only moves the dots, which read it on their own clock.
  const isVoiceLevel = event.kind === "voiceEvent" && event.ev.type === "level";
  // "asked" only writes down which conversation the daemon put the question in, which nothing on the card draws, so it is not worth a rebuild and a window resize mid-question.
  if (
    event.kind !== "type" &&
    event.kind !== "asked" &&
    !justFinished &&
    !patched &&
    !isVoiceLevel
  )
    render(view);
  // Only the notice's own events restart its time: a brief that arrived while a question was being answered must not be held up by every tool event that follows.
  if (event.kind.startsWith("notice")) armNotice(view);
  if (result.effect?.kind === "close") hideWindow();
  // A failed ask carries its detail on the turn, and gets no tick.
  const turns = view.matters[view.current]?.turns;
  if (justFinished && view.state === "answered" && !talking && !turns?.[turns.length - 1]?.detail) finished();
  showBar();
  if (talking && event.kind !== "type") drawBox(true);
  if (result.effect?.kind === "openNotice")
    openNotice(result.effect.place, result.effect.id);
  if (result.effect?.kind === "noticeAct")
    actOnNotice(result.effect.notice, result.effect.act);
  if (result.effect?.kind === "ask") {
    startAsk(result.effect.question, result.effect.conversation);
    startStepTicker();
  }
  if (result.effect?.kind === "startJob") {
    startJob(result.effect.goal);
    startStepTicker();
  }
  if (result.effect?.kind === "stopJob") void jobStop(result.effect.id);
  if (result.effect?.kind === "answerJob")
    void jobAnswer(result.effect.id, result.effect.text);
  if (justFinished) {
    stopStepTicker();
    collapseStepsThenRender();
  }
  if (before !== "answered" && view.state === "answered") {
    if (devEvidenceOpen && !view.evidenceOpen)
      dispatch({ kind: "toggleEvidence" });
    askNextDevQuestion();
  }
}

/** Plays the 200ms shrink when a finished turn's step list is about to fold down to its one-line summary, instead of the next render just snapping straight to the short form. Runs the instant a turn finishes, while the full list from the render before this one is still on screen: measures its current height, then transitions it to nothing before the deferred render() below settles the DOM into its normal (unanimated) collapsed shape. Plain immediate render instead — no animation — when there is nothing to collapse to (stepsCollapsed says no, e.g. a step failed and stays expanded) or the viewer asked for reduced motion. Input: none, reads the view and the DOM the last render left behind. Output: nothing. */
function collapseStepsThenRender(): void {
  const turns = view.matters[view.current]?.turns ?? [];
  const last = turns[turns.length - 1];
  const wrap = root.querySelector<HTMLElement>(".steps");
  if (
    !last ||
    !wrap ||
    reduce ||
    !stepsCollapsed(last.steps ?? [], view.stepsOpen)
  ) {
    render(view);
    return;
  }
  wrap.style.height = `${wrap.getBoundingClientRect().height}px`;
  wrap.style.overflow = "hidden";
  void wrap.offsetHeight; // commits the explicit height above so the transition below has something to animate away from, instead of starting from "auto"
  wrap.style.transition = "height 200ms ease, opacity 200ms ease";
  requestAnimationFrame(() => {
    wrap.style.height = "0px";
    wrap.style.opacity = "0";
  });
  clearTimeout(collapseTimer);
  collapseTimer = setTimeout(() => {
    collapseTimer = undefined;
    render(view);
  }, 200);
}

/** Sends the question that has just been put on the pending turn: to the daemon when it answered the last probe, to the mock script under ?mock=1, and otherwise straight to the offline sentence in the answer slot. Input: the question, and the conversation to append it to, or undefined to have the daemon open one (see askConversation). Output: nothing; the answer arrives later as daemon events. */
function startAsk(q: string, conversation: string | undefined): void {
  const m = view.matters[view.current];
  if (!m) return;
  if (daemonUp) {
    askId = undefined;
    // The screen context is read behind the show rather than before it (see hydrate), and a question about what is on screen is worth nothing without it, so the ask waits for that read. The wait is bounded by the read's own deadline: readJson gives up after READ_TIMEOUT_MS (3s, see daemon.ts) and answers null, which leaves contextText as it was and sends the question with whatever the matter already carried.
    void Promise.resolve(contextRead)
      .then(() => ask(q, view.contextText || m.context, conversation))
      .then((res) => {
        askId = res.id;
        // The daemon says which conversation it stored the question in. Writing it down here is the whole of the follow-up: the next question names it, and the daemon then puts the turns already in it in front of the model.
        if (res.conversationId)
          dispatch({ kind: "asked", conversationId: res.conversationId });
      })
      .catch(() =>
        offline("June's daemon stopped answering, so I could not look this up."),
      );
  } else if (mockMode) {
    scheduleAnswer(m.id);
  } else {
    offline("June's daemon is not running, so I cannot look anything up.");
  }
}

/** Starts a computer-use job for a goal, the "do:" counterpart to startAsk. Input: the goal in the user's own words. Output: nothing; the job's progress arrives later as "act" daemon events, matched against jobId once the POST /act reply names it. */
function startJob(goal: string): void {
  if (!daemonUp) {
    offline("June's daemon is not running, so I cannot start that.");
    return;
  }
  jobId = undefined;
  void actStart(goal).then((id) => {
    if (!id) {
      offline("June's daemon would not start that job.");
      return;
    }
    jobId = id;
    dispatch({ kind: "jobStarted", id });
  });
}

/** The daemon's id for the dictation on screen, undefined while the microphone is closed. The window matches the daemon's own "dictation" event against it, because that event is how a dictation the silence gate ended gets its words back. */
let dictateId: string | undefined;

/** The open dictation's start request, awaited by endDictation so a key pressed before the daemon answered still stops the right recording. */
let dictation: Promise<string> | undefined;

/** Whether the dictation on screen has already had its words applied. The transcript can arrive twice — once on the daemon's event and once on a stop reply — and only the first of them is used. */
let dictateTaken = true;

/** Opens the daemon's microphone and puts the window into its listening look. Input: none. Output: nothing; the transcript arrives later through finishDictation, from whichever of the two sources gets there first. */
function beginDictation(): void {
  // Dictation and a live session would fight over the same microphone, and there is nothing to dictate into when the daemon is down.
  if (!daemonUp || view.voice || dictation) return;
  dictateId = undefined;
  dictateTaken = false;
  dispatch({ kind: "dictating" });
  // The microphone opens only once GET /components has said voice typing is there at all: the daemon opens it regardless, and a person talked for up to two minutes before learning the words had nowhere to go. Only "not_installed" stops it, since a failed or downloading update can leave a whisper that works; a daemon that does not answer the read is left to try.
  dictation = voiceTypingState().then((state) => {
    if (state === "not_installed") throw new DictationRefused(VOICE_TYPING_MISSING);
    return startDictation();
  });
  dictation
    .then((id) => {
      dictateId = id;
    })
    .catch(async (e) => failDictation(await dictationProblem(e)));
}

/** Whether a stop has gone to the daemon and not come back. The transcript can take minutes to arrive (whisper queues behind a meeting decode), and until it does the view still says the window is dictating — so without this a second Space would call endDictation again, and the daemon, having already closed that recording, would answer that second stop with a 404 and an empty transcript, which is then taken as the words and drops the real ones as a duplicate. */
let dictateStopping = false;

/** Closes the microphone, if the daemon has not already closed it itself. Input: none. Output: a promise for when the transcript has been applied. */
async function endDictation(): Promise<void> {
  const started = dictation;
  if (!started || dictateStopping) return;
  dictateStopping = true;
  try {
    finishDictation(await stopDictation(await started));
  } catch (e) {
    failDictation(await dictationProblem(e));
  } finally {
    dictateStopping = false;
  }
}

/** What the input says when voice typing was never set up. Talking for a minute and then reading "Dictation failed." lost the words and said nothing about why. */
const VOICE_TYPING_MISSING = "Voice typing isn't set up. Add it in June's Settings, under Local features.";

/** What voice typing's state explains about a dictation that failed. Input: the state off GET /components, "" when unknown. Output: the sentence, or "" when the state explains nothing. A failed or downloading state is said only after a failure, never to stop the microphone opening (see beginDictation). */
function voiceTypingLine(state: string): string {
  if (state === "not_installed") return VOICE_TYPING_MISSING;
  if (state === "failed") return "Voice typing's set-up didn't finish. Try it again in June's Settings, under Local features.";
  if (state === "queued" || state === "installing") return "Voice typing is still downloading. Try again once it's done.";
  return "";
}

/** Why a dictation could not be done, in words. Input: what the start or the stop threw. Output: the daemon's own sentence when it gave one, what GET /components says about voice typing when that explains it, and otherwise "". */
async function dictationProblem(e: unknown): Promise<string> {
  if (e instanceof DictationRefused && e.message) return e.message;
  return voiceTypingLine(await voiceTypingState());
}

/** Says the dictation could not be done, once, whether the microphone would not open or whisper would not transcribe. Input: why, "" when there is nothing more to say than that it failed. Output: nothing. A reason stays up long enough to be read. */
function failDictation(reason = ""): void {
  if (dictateTaken) return;
  dictateTaken = true;
  dictation = undefined;
  dispatch({ kind: "dictationFailed", text: reason });
  clearHintSoon(reason ? 6000 : 1000);
}

/** Puts the words of a finished dictation into the input, once, whichever source they came from. Input: the transcript, empty when nothing was said. Output: nothing; an empty transcript leaves the input alone and shows a one-second hint instead. */
function finishDictation(text: string): void {
  if (dictateTaken) return;
  dictateTaken = true;
  dictation = undefined;
  dispatch({ kind: "dictated", text });
  clearHintSoon();
}

/** Takes the hint back down a moment after it went up, if one did. Input: how long it stays, a second unless said otherwise. Output: nothing. */
function clearHintSoon(ms = 1000): void {
  if (view.hint) setTimeout(() => dispatch({ kind: "hint", text: "" }), ms);
}

/** Starts a live voice session, or ends the one already running. Input: none. Output: a promise for when the daemon has answered. */
async function toggleVoice(): Promise<void> {
  if (!daemonUp) return;
  if (view.voice) return stopVoice();
  let id: string | null;
  try {
    id = await voiceStart();
  } catch (e) {
    // The daemon refused with a sentence, most often that there is no Gemini API key; shown nothing, the hotkey looked as if it had not been pressed.
    offline(e instanceof Error ? e.message : String(e));
    return;
  }
  if (id) {
    dispatch({ kind: "voiceOn", id });
    clearHintSoon();
  }
}

/** Ends the live voice session and returns the window to its resting look. Input: none. Output: a promise for when the daemon has released the microphone. */
async function stopVoice(): Promise<void> {
  await voiceStop();
  dispatch({ kind: "voiceOff" });
}

/** Puts one sentence in the answer slot and moves the view to answered, for the cases where nothing was asked of the daemon at all. Input: the sentence. Output: nothing. */
function offline(text: string): void {
  dispatch({
    kind: "daemonEvent",
    ev: { id: "", type: "error", text, evidence: [] },
  });
}

/** After the ~900ms "asking" delay, fills the pending turn in from the mock script. Input: the matter id asked of. Output: nothing. */
function scheduleAnswer(matterId: string): void {
  setTimeout(
    () => {
      const m = view.matters.find((x) => x.id === matterId);
      if (!m || m.turns.length === 0) return;
      const idx = Math.min(m.turns.length - 1, venueScript.length - 1);
      const script =
        matterId === "venue"
          ? venueScript[idx]
          : { a: "Nothing else on this yet.", evidence: undefined };
      const turns = m.turns
        .slice(0, -1)
        .concat([
          {
            ...m.turns[m.turns.length - 1],
            a: script.a,
            evidence: script.evidence,
          },
        ]);
      dispatch({ kind: "answered", patch: { turns } });
    },
    reduce ? 50 : 900,
  );
}

// Both microphone keys are bound to the document in the capture phase rather than to the input: the desktop hotkey shows this window and the next key press can land before the input has taken focus, and every voice turn rebuilds the card, which would take a listener on the input with it. Capturing also means the input's own Enter and Escape never see a key that stopped a dictation.
document.addEventListener(
  "keydown",
  (e) => {
    // A key typed into any field but the question's own belongs to that field.
    if ((e.target as HTMLElement | null)?.matches?.("input:not(.q), textarea")) return;
    if (e.code === "Space" && e.shiftKey) {
      e.preventDefault();
      void toggleVoice();
      return;
    }
    // Every control on the card is pressed with Space: the two fold-out headers, which carry role="button" (see bindFold), and the notice's own actions, the voice stop and a job's stop and pause, which are native buttons and so carry no role attribute at all. A Space that belongs to one of them is not a Space that opens the microphone.
    if ((e.target as HTMLElement | null)?.closest?.('button, [role="button"]')) return;
    const value = root.querySelector<HTMLInputElement>(".q")?.value ?? "";
    const action = dictationKey(
      e,
      value.trim() === "",
      view.dictating === true,
      dictateStopping,
    );
    if (!action) return;
    e.preventDefault();
    e.stopPropagation();
    if (action === "start") beginDictation();
    else void endDictation();
  },
  true,
);

function onInputKeydown(e: KeyboardEvent): void {
  if (e.key === "Enter") {
    e.preventDefault();
    // Ctrl+Enter is the way to ask something unrelated without waiting the few minutes out: it drops the thread in hand so the daemon opens a new conversation for this question. Plain Enter carries on in the thread (see askConversation), which is what a follow-up needs.
    dispatch({ kind: "enter", fresh: e.ctrlKey });
  } else if (e.key === "Escape") {
    e.preventDefault();
    dispatch({ kind: "escape" });
  }
}

// Tauri wiring; harmless in a plain browser.
/** Hides the OS window. Replaced by the real one below when this page is running inside Tauri. */
let hide: () => Promise<void> = async () => {};
/** Hides the hover and stops the step ticker with it, whichever way the hide was asked for — Escape or the card being clicked through. Input: none. Output: nothing. */
function hideWindow(): void {
  stopStepTicker();
  clearDeferredWrites();
  void hide().catch((e) => console.error("june: hiding the window failed", e));
}
/** How wide the hover is, in logical pixels: the width of the ask card. */
const HOVER_WIDTH = 720;
/** The room the window keeps above the pill and for its shadow. */
const BAR_MARGIN = 32;
/** The room beside the card for its shadow. */
const CARD_GUTTER = 18;
/** The smallest height a press can be aimed at. */
const MIN_TARGET = 32;
/** How wide the hover is while a live voice session runs, in logical pixels. A voice session has no composer and no thread — a state word, the dot wave, two clipped transcript lines and the stop control — and all of that sits centred, so at the ask card's own 720 the sides were empty. */
const VOICE_WIDTH = 580;

/** Sizes the OS window to the rendered content so the empty state is a short strip and an answer grows the window, keeping it anchored to the dock whenever that height changes while the window is visible. Input: none. Output: the logical size the window was set to. */
let fitWindow: () => Promise<{ width: number; height: number }> = async () => ({
  width: HOVER_WIDTH,
  height: 0,
});

/** What the Tauri shell hands this module: the window itself, the desktop the placement reads, the one focus request, and a way to hear the toggle hotkey. Passed in rather than reached for, so the show, the bar and the sizing can all be driven from a fake — under jsdom getCurrentWindow() throws, and everything wired up below it was unreachable from any test. */
export interface Shell {
  win: WinLike;
  desktop: Desktop;
  raise: () => Promise<void>;
  /** Gives the keyboard back to the window that had it before `raise`. */
  release?: () => Promise<void>;
  onToggle: (run: () => void) => void;
  /** Called with true when the daemon is about to photograph the screen and false once it has. June's hover is drawn over whatever the user was looking at, so a picture taken while it is up has June's own card in the middle of the thing the question was about. Optional: a shell that cannot listen for it simply never steps out of the picture. */
  onConceal?: (run: (hiding: boolean) => void) => void;
  /** Hands over each event the shell reads off the daemon's stream. Optional: without it this page reads the stream itself. */
  onDaemonEvent?: (run: (ev: DaemonEvent) => void) => void;
  /** Keeps the bar on screen while the card is closed. Optional: without it closing the card just hides the window. */
  bar?: {
    monitor: () => Promise<MonitorLike | null>;
    /** Lets only this rectangle take clicks, or the whole window for null. False means this system cannot, so no bar is shown. */
    clickable: (rect: [number, number, number, number] | null) => Promise<boolean>;
  };
}

/** Wires the window calls this module cannot make on its own: hide, fitWindow, the bar and the toggle hotkey. Input: the shell. Output: nothing; the module-level bindings above are what it leaves behind. */
export function wireWindow(shell: Shell): void {
  const { win, desktop } = shell;
  shellEvents = shell.onDaemonEvent !== undefined;
  shell.onDaemonEvent?.(onDaemonEvent);
  releaseKeyboard = () => void shell.release?.().catch((e) => console.error("june: could not give the keyboard back", e));
  /** Whether this system can pass clicks through part of a window. If it can, one window is placed once and never hidden, moved or resized, and the bar and the card are both drawn in it. If it cannot, the window is only as big as the pill or the card, and is hidden while there is nothing to show. */
  let passes = false;
  /** The card window's last logical width. */
  let lastWidth = 0;
  let placed = "";
  /** Sizes the window and centres it under the main monitor's top bar. The height is the work area's when none is given. Does nothing when nothing changed. */
  const place = async (width: number, height?: number): Promise<void> => {
    const monitor = await shell.bar?.monitor();
    if (!monitor) return;
    const area = usableArea(monitor);
    const scale = monitor.scaleFactor || 1;
    const key = JSON.stringify([area, scale, width, height]);
    if (key === placed) return;
    placed = key;
    await win.setSize(new PhysicalSize(Math.round(width * scale), height ? Math.round(height * scale) : area.height));
    const at = barPlacement(monitor, { width, height: height ?? 0 });
    await win.setPosition(new PhysicalPosition(at.x, at.y));
    document.body.style.setProperty("--thread-max", `${threadMaxHeight(area, scale)}px`);
  };
  barShown = (pill, resting) => {
    if (passes) {
      if (!pill.width) return void shell.bar?.clickable([0, 0, 0, 0]);
      const height = Math.max(MIN_TARGET, Math.ceil(pill.height));
      const top = (surfaceEl?.getBoundingClientRect().top ?? 8) - (height - Math.ceil(pill.height)) / 2;
      void shell.bar?.clickable([Math.round((HOVER_WIDTH - pill.width) / 2), Math.round(top), Math.ceil(pill.width), height]);
      return;
    }
    void (async () => {
      if (resting) return win.hide();
      await place(pill.width, pill.height + BAR_MARGIN);
      await win.show();
    })().catch((e) => console.error("june: showing the bar failed", e));
  };

  /** Lets the card take clicks, once its size is known. */
  const openRegion = async (): Promise<void> => {
    const card = root.getBoundingClientRect();
    await shell.bar?.clickable([Math.round(card.left), Math.round(card.top), Math.ceil(card.width), Math.ceil(card.height)]);
  };
  const closeCard = async (): Promise<void> => {
    cardOpen = summoned = false;
    (document.activeElement as HTMLElement | null)?.blur?.();
    const gone = surface?.leave(root);
    await shell.release?.();
    await gone;
    if (cardOpen) return;
    document.body.classList.remove("open");
    root.getAnimations?.().forEach((a) => a.cancel());
    shown = undefined;
    showBar();
  };
  /** The window as the card sees it where clicks cannot pass: visible only while open, and hiding it leaves the bar behind. */
  const card: WinLike = {
    isVisible: async () => cardOpen,
    show: async () => {
      cardOpen = true;
      await win.show();
    },
    hide: async () => {
      cardOpen = summoned = false;
      await win.hide();
      if (!shell.bar) return;
      document.body.classList.remove("open");
      showBar();
    },
    setPosition: (p) => win.setPosition(p),
    setSize: (s) => win.setSize(s),
    scaleFactor: () => win.scaleFactor(),
  };
  hide = () => (passes ? closeCard() : card.hide());

  // The monitor and dock this open used, held for as long as the window stays up so that an answer growing the window keeps sitting where it opened instead of following the pointer onto another screen.
  let placeCtx: PlaceContext | null = null;

  // The card does not fill the window: the body keeps a gutter around it so the card's shadow has somewhere to fall, so the window has to be as tall as the card's bottom edge plus that gutter. Growing it downwards alone would walk it off the position it opened at, so every height change is followed by a move (see winplace.fitWindow).
  let lastHeight = 0;
  fitWindow = async () => {
    if (!cardOpen && shell.bar) return { width: 0, height: 0 };
    if (passes) {
      const width = view.voice ? VOICE_WIDTH : HOVER_WIDTH;
      root.style.width = `${width - 2 * CARD_GUTTER}px`;
      await openRegion();
      return { width, height: 0 };
    }
    const gutter =
      parseFloat(getComputedStyle(document.body).paddingBottom) || 0;
    const bottom = root.getBoundingClientRect().bottom;
    const height = Math.max(96, Math.ceil(bottom + gutter));
    const width = view.voice ? VOICE_WIDTH : HOVER_WIDTH;
    const changed = height !== lastHeight || width !== lastWidth;
    lastHeight = height;
    lastWidth = width;
    const size = { width, height };
    await winplaceFitWindow(card, size, changed, placeCtx);
    return size;
  };
  /** Sets the thread's ceiling for the screen this open landed on; the stylesheet reads it as --thread-max and scrolls the thread inside itself past it. The cap is written as CSS pixels, so it is worked out with this window's own scale factor rather than with the pointer monitor's, which is a different number on a mixed-DPI desk. Input: the placement context, or null when no monitor was resolved. Output: nothing. */
  const capThread = async (ctx: PlaceContext | null): Promise<void> => {
    if (!ctx) return;
    const cap = threadMaxHeight(ctx.work, await win.scaleFactor());
    document.body.style.setProperty("--thread-max", `${cap}px`);
  };
  // The hover is a dock-type window so that it stacks above ordinary windows without the always-on-top flag that stops other windows being focused (see arm_hover in lib.rs). Mutter never gives a dock the keyboard on its own and a click on one moves no focus at all, so a press inside the hover has to ask for it, or everything typed after clicking the card would go to whatever window had the keyboard before.
  root.addEventListener("pointerdown", () => {
    void shell.raise().catch((e) => console.error("june: could not take the keyboard", e));
  });
  // The daemon takes the hover off the screen for the moment it photographs the screen, and puts it back only if it was up in the first place. Nothing else about the window changes: no re-placing, no re-sizing, so it comes back where it was rather than where it would be opened.
  let concealed = false;
  shell.onConceal?.((hiding) => {
    // Where clicks pass the window stays mapped. It goes transparent only when it shows something to read, so a resting bar never blinks.
    if (passes) {
      const reading = cardOpen || boxed || view.notice !== undefined || barEl?.dataset.state === "ask";
      document.body.style.opacity = hiding && reading ? "0" : "";
      return;
    }
    void (async () => {
      if (hiding) {
        if (concealed || !(await win.isVisible())) return;
        concealed = true;
        await win.hide();
        return;
      }
      if (!concealed) return;
      concealed = false;
      await win.show();
    })().catch((e) => console.error("june: could not step out of the picture", e));
  });

  // The desktop hotkey signals the Rust side, which emits an event the shell passes on here; showing and hiding from here keeps every window call on the main loop.
  let ready: Promise<void> = Promise.resolve();
  // The box: the pill grown, for one-press answers. It takes the keyboard only when pressed or opened by the hotkey.
  let held = false;
  let hasKeys = false;
  let pointerY = 0;
  let opening: ReturnType<typeof setTimeout> | undefined;
  let closing: ReturnType<typeof setTimeout> | undefined;
  const takeKeys = async (): Promise<void> => {
    if (hasKeys) return;
    hasKeys = held = true;
    // The screen is read before this window takes the keyboard.
    await beforeShow();
    if (!hasKeys) return;
    await shell.raise();
    if (!hasKeys) return shell.release?.();
    if (!boxEl?.contains(document.activeElement)) boxEl?.querySelector("input")?.focus();
  };
  const openBox = (keys: boolean): void => {
    if (cardOpen) return;
    boxed = true;
    read = false;
    document.body.classList.add("boxed");
    drawBox();
    surface?.enter(...(boxEl ? [boxEl] : []));
    // Connects again, so a restarted daemon's token and the call's state are current.
    if (passes) void place(HOVER_WIDTH);
    if (keys) void takeKeys();
    else void beforeShow();
  };
  /** Shows an item in the app window, or the whole page for "", with the box out of its way. */
  const showInApp = (id: string): void => {
    closeBox();
    openNotice("work", id);
  };
  const closeBox = (): void => {
    if (!boxed) return;
    // A window that is hidden or shrinks away from the pointer hears of no leaving.
    boxed = held = summoned = over = false;
    clearTimeout(closing);
    if (boxEl) boxEl.style.minHeight = "";
    (document.activeElement as HTMLElement | null)?.blur?.();
    if (hasKeys) releaseKeyboard();
    hasKeys = false;
    document.body.classList.remove("boxed");
    jobs = barwork.seen(jobs);
    failed = false;
    shown = undefined;
    catchUp();
  };
  surfaceEl?.addEventListener("pointerenter", () => {
    over = true;
    clearTimeout(closing);
    dispatch({ kind: "noticeHold" });
    if (!boxed && !cardOpen) opening = setTimeout(() => openBox(false), HOVER_OPEN_MS);
  });
  surfaceEl?.addEventListener("pointerleave", () => {
    over = false;
    clearTimeout(opening);
    dispatch({ kind: "noticeRelease" });
    catchUp();
    // A conversation stays open when the pointer drifts off.
    closing = setTimeout(() => held || talking || closeBox(), HOVER_CLOSE_MS);
  });
  surfaceEl?.addEventListener("pointermove", (e) => {
    pointerY = e.clientY - surfaceEl.getBoundingClientRect().top;
    // A box held tall under the pointer follows it up.
    const kept = parseFloat(boxEl?.style.minHeight ?? "");
    if (boxEl && kept > pointerY + 22) boxEl.style.minHeight = `${pointerY + 22}px`;
  });
  window.addEventListener("blur", () => {
    held = hasKeys = false;
    if (!over && !talking) closeBox();
  });
  boxEl?.addEventListener("pointerdown", (e) => {
    if ((e.target as HTMLElement).closest("input, textarea")) void takeKeys();
  });
  boxEl?.addEventListener("input", () => {
    held = true;
    fitDraft(boxEl);
    catchUp();
  });
  boxEl?.addEventListener("keydown", (e) => {
    // Ctrl+Enter asks in a fresh conversation.
    if (e.key === "Enter" && e.ctrlKey && (e.target as HTMLElement).matches("input")) {
      e.preventDefault();
      return ask((e.target as HTMLInputElement).value.trim(), true);
    }
    if (e.key !== "Escape") return;
    if (view.notice && !shownBox?.question?.need) {
      closeNotice(view.notice);
      dispatch({ kind: "noticeRelease" });
      dispatch({ kind: "noticeGone" });
    }
    closeBox();
  });
  boxEl?.addEventListener("click", (e) => {
    const t = e.target as HTMLElement;
    const button = t.closest("button");
    const { question, offer } = shownBox ?? boxNow();
    // A press on a question that has only just taken another's place is not meant for it.
    if (t.closest(".need") && Date.now() < deafUntil) return;
    // The box keeps its height under the pointer while an answer changes what is in it.
    boxEl.style.minHeight = over ? `${pointerY + 22}px` : "";
    if (button?.matches("[data-back]")) {
      talking = false;
      return drawBox(true);
    }
    if (button?.matches("[data-retry]")) return ask(shownBox?.talk?.q ?? "", false);
    const job = currentJobView();
    if (button?.dataset.job === "stop" && job) return void jobStop(job.id);
    if (button?.dataset.job === "pause" && job) return void actPauseResume(job.id, job.state !== "paused");
    if (button?.matches(".more")) return showInApp("");
    if (button?.matches("[data-stop]")) {
      button.disabled = true;
      return void meetingStop().then((ok) => void (ok || tryAgain("Could not stop the recording.")));
    }
    if (button?.matches("[data-offer]") && offer) {
      button.disabled = true;
      return void codeStart(offer.goal, offer.dir).then((ok) => void (ok || tryAgain("Could not start it.")));
    }
    const act = button?.dataset.act;
    if (question && !question.need && view.notice && (act !== undefined || t.closest(".need"))) {
      const { notice } = view;
      // The pointer is on the box, and a held notice ignores noticeGone.
      dispatch({ kind: "noticeRelease" });
      if (act === "open" && notice.kind === "card") actOnNotice(notice, act);
      dispatch(act === "dismiss" ? { kind: "noticeGone" } : act ? { kind: "noticeAct", act } : { kind: "noticeClick" });
      if (!view.notice) closeNotice(notice);
      if (act === undefined || act === "open") closeBox();
      return;
    }
    const need = question?.need;
    if (!need || act === undefined) return;
    if (act === "") closeAsk(need);
    else if (need.source === "draft" || need.source === "chat") void pressDraft(need, act, boxEl.querySelector("textarea")?.value ?? "");
    else if (act === "open") showInApp(need.id);
    else void answerAsk(need, act).then((sent) => void (sent || tryAgain("Could not send. Try again.")));
  });
  /** Asks June in the box, where the answer is written under the question. */
  const ask = (text: string, fresh: boolean): void => {
    if (!text || !boxEl) return;
    const input = boxEl.querySelector("input");
    if (input) input.value = "";
    talking = true;
    dispatch({ kind: "type", value: text });
    dispatch({ kind: "enter", fresh });
  };
  boxEl?.addEventListener("submit", (e) => {
    e.preventDefault();
    const input = boxEl.querySelector("input") as HTMLInputElement;
    const text = input.value.trim();
    if (!text) return;
    input.value = "";
    // The keyboard is in use, so there is no pointer to keep the box under.
    boxEl.style.minHeight = "";
    const { answers, question } = shownBox ?? boxNow();
    if (answers)
      return void answerAsk(question?.need, text).then((sent) => {
        if (sent) return;
        input.value = text;
        boxEl.insertAdjacentHTML("beforeend", `<p class="quiet nf">Could not send. Try again.</p>`);
      });
    ask(text, false);
  });
  leaveScreen = () => {
    closeBox();
    if (cardOpen) void (passes ? closeCard() : card.hide());
  };
  const hotkey = (): void | Promise<void> => {
    if (boxed) return closeBox();
    if (cardOpen) return closeCard();
    summoned = call !== undefined;
    openBox(true);
  };
  const toggle = (): void => {
    void ready
      .then(() => {
        if (passes) return hotkey();
        if (boxed) return closeBox();
        summoned = call !== undefined;
        return toggleCard();
      }).catch((e) => console.error("june: the toggle failed", e));
  };
  const toggleCard = (): Promise<void> =>
    toggleWindow(card, {
      // Probe the daemon and open its stream before this window takes focus; what fills the card in follows behind the show (see beforeShow and hydrate).
      beforeShow: async () => {
        await beforeShow();
        await win.hide();
        // The card counts as open from here, so nothing the bar does can narrow the clickable area under it.
        cardOpen = true;
        await shell.bar?.clickable(null);
        document.body.classList.add("open");
        // A wave drawn while the card was off screen starts moving now.
        animateDots(root, levels);
        lastHeight = 0;
      },
      openContext: async () => {
        placeCtx = await resolveContext(desktop);
        await capThread(placeCtx);
        return placeCtx;
      },
      sizeToContent: fitWindow,
      raise: shell.raise,
      focusInput: () => root.querySelector<HTMLInputElement>(".q")?.focus(),
    });
  shell.onToggle(toggle);
  // GTK can hand the whole window back to the pointer on a resize, so the clickable area is sent again.
  window.addEventListener("resize", () => {
    if (passes) void place(HOVER_WIDTH);
    if (cardOpen) fit();
    else showBar();
  });
  // A press on the pill opens the box, the same as the hotkey.
  barEl?.addEventListener("click", (e) => {
    if ((e.target as HTMLElement).closest(".stop")) void meetingStop();
    else if (!cardOpen) openBox(true);
  });
  // The resting pill's target is taller than the surface, so a press just outside it is a press on the pill.
  document.addEventListener("click", (e) => {
    if (e.target === document.body && !cardOpen && barEl?.dataset.state === "rest") openBox(true);
  });
  // The window starts hidden, so the card starts closed.
  cardOpen = false;
  const bar = shell.bar;
  if (bar)
    ready = (async () => {
      passes = await bar.clickable([0, 0, 1, 1]);
      document.body.classList.remove("open");
      if (passes) await place(HOVER_WIDTH);
      showBar();
      if (passes) await win.show();
    })().catch((e) => console.error("june: showing the bar failed", e));
}

try {
  const win = getCurrentWindow();
  // Where the dock is, asked for on every open and every notice. The Rust side answers from a reading it holds for 30 seconds (DOCK_CACHE_FOR in lib.rs), because reading it forks up to six gsettings processes, so moving the dock takes effect on the first hotkey press after that cache expires rather than on the very next one. Nothing here needs a fresher answer than that: the notice is placed against the same reading as the hover, and a dock does not move between one keypress and the next. The last answer is kept as the fallback, and the first one is a bottom dock that reserves no space, which is also what the Rust side returns when it can read nothing.
  let dock: Dock = { edge: "bottom", clearance: 0 };
  wireWindow({
    win,
    desktop: {
      monitors: () => availableMonitors(),
      pointer: () => cursorPosition(),
      focused: () => currentMonitor(),
      dock: async () => {
        dock = await invoke<Dock>("dock_anchor").catch(() => dock);
        return dock;
      },
    },
    raise: () => invoke("raise"),
    release: () => invoke("release"),
    bar: {
      monitor: () => primaryMonitor(),
      clickable: (rect) => invoke<boolean>("input_region", { rect }).catch(() => false),
    },
    onDaemonEvent: (run) => {
      void listen<string>("june://daemon-event", (e) => run(JSON.parse(e.payload) as DaemonEvent)).catch((e) =>
        console.error("june: the daemon event listener would not attach", e),
      );
    },
    onToggle: (run) => {
      void listen("june://toggle", run).catch((e) =>
        console.error("june: the toggle listener would not attach", e),
      );
    },
    onConceal: (run) => {
      void listen("june://conceal", () => run(true)).catch((e) =>
        console.error("june: the conceal listener would not attach", e),
      );
      void listen("june://reveal", () => run(false)).catch((e) =>
        console.error("june: the reveal listener would not attach", e),
      );
    },
  });
} catch {
  /* not inside Tauri */
}

// Theme choice: the dev switch wins, then the setting the app window's Settings screen stored, and nothing stored leaves it to the desktop.
void applyTheme(devTheme ? themeChoice(devTheme) : readTheme());

// The hover is shown and hidden rather than reloaded, so the choice read above would otherwise be the only one this page ever saw, and a theme picked in the app window afterwards would never reach it. The storage event fires here whenever the app window writes the key, which is what makes that change land while the hover is still up. A page opened with ?theme= is being held at one theme on purpose, so it does not follow.
if (!devTheme) {
  window.addEventListener("storage", (e) => {
    const choice = themeFromStorage(e);
    if (choice) void applyTheme(choice).then(showBar);
  });
}

onNoticeClosed((closed) => {
  waiting = waiting.filter((n) => !closed(n));
  if (!view.notice || !closed(view.notice)) return;
  dispatch({ kind: "noticeRelease" });
  dispatch({ kind: "noticeGone" });
});

/** Dev switch ?bar=rest|listen|speak|record|done|notice|jobs|ask: closes the card into the bar with made-up facts, so each state can be photographed. */
const devBar = devMode ? params.get("bar") : null;
if (devBar) {
  cardOpen = false;
  document.body.classList.remove("open");
  if (devBar === "listen" || devBar === "speak") {
    view = { ...view, voice: "dev", voiceState: devBar === "speak" ? "speaking" : "listening", voiceLevel: { mic: 0.5, speaker: 0.5 } };
  }
  if (devBar === "speak") view = { ...view, matters: [{ ...placeholderMatter(), turns: [{ q: "", a: "Four are done and checked. One needs you: the login fix changes the database." }] }] };
  if (devBar === "record") {
    call = { name: "Platform sync", startedAt: Date.now() - 760_000 };
    heard = { mic: 0.5, speaker: 0.2 };
  }
  if (devBar === "done") done = true;
  if (devBar === "jobs") jobs = [{ id: "a", state: "done", moves: 1 }, { id: "b", state: "done", moves: 1 }, { id: "c", state: "running", moves: 2 }, { id: "d", state: "running", moves: 5 }, { id: "e", state: "queued", moves: 0 }];
  if (devBar === "ask") asked = { id: "job:a", title: "Fix the login bug", question: "The login fix works, but it changes the database. Ship it?", dir: "/home/me/june" };
  if (devBar === "notice") view = { ...view, notice: { title: "The login fix works, but it changes the database.", body: "Ship it now, or hold it for review.", place: "", id: "", kind: "brief", actions: [{ key: "default", label: "Open" }, { key: "hour", label: "In an hour" }] } };
}
render(view);
showBar();
