import { primaryMonitor, getCurrentWindow } from "@tauri-apps/api/window";
import { allow, approve, NOT_IN_FRONT, replyOf, say, sentTo, type Posted, hold } from "./actions";
import { stageLacks, stepStage, stepTell } from "./step";
import { invoke } from "@tauri-apps/api/core";
import { applyTheme, readTheme, themeChoice } from "./shared/theme";
import { listen } from "@tauri-apps/api/event";
import { PhysicalPosition, PhysicalSize } from "@tauri-apps/api/dpi";
import {
  noticeActionLine,
  NOTICE_MS,
  placeholder,
  placeholderMatter,
  step,
  stepLabel,
  themeFromStorage,
  voiceStateWord,
  type JobMeta,
  type View,
} from "./state";
// The key a clicked notice's target is left under is defined beside the code in the app window that reads it, so there is one spelling of it rather than two.
import { OPEN_AT_KEY } from "./app/state";
import { isJobLive } from "./shared/job";
import { closeNotice, nameOf, onNoticeClosed } from "./shared/notice";
import { costLine } from "./next/format";
import type { DaemonEvent, Notice } from "./shared/wire";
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
import { renderLevelEvent, type LevelDetail } from "./waveform";
import { animateDots, createBar, leavesPicture, type Bar, type BarInput } from "./bar";
import { markPageSeen, pageSeen, SEEN_KEY } from "./shared/seen";
import { boxStep } from "./box-step";
import { type Box, boxModel, boxSaid, boxShowsToRead, DEAF_MS, needsYou, type Page, type Said, type Talk, type Voice } from "./box";
import { boxHtml, endOfField, fitDraft, jobsHtml } from "./box-view";
import { createSurface, type Surface } from "./surface";
import * as barwork from "./barwork";
import { barPlacement, usableArea, threadMaxHeight, type MonitorLike, type WinLike } from "./winplace";

const reduce = matchMedia("(prefers-reduced-motion: reduce)").matches;
/** How long the pointer rests on the pill before the box opens, and is away before it closes. */
const HOVER_OPEN_MS = 300;
/** The states of the pill that wait for the owner. */
const WAITS = ["notice", "ask", "answer"];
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
// ?dictate=1 opens the microphone on load and ?voice=1 starts a live session, so both states can be reached without a hand on the keyboard.
const devDictate = devMode && params.get("dictate") === "1";
const devVoice = devMode && params.get("voice") === "1";
if (devPort) setPort(devPort);

let view: View = mockMode ? initialView() : emptyView();

/** The call being recorded, as /meetings/live last described it. */
let call: BarInput["call"];
/** Whether the short tick is showing. */
let failed = false;
let done = false;
let doneTimer: ReturnType<typeof setTimeout> | undefined;
/** How long the tick stays up. */
const DONE_MS = 4000;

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
/** Tells the shell where the open box takes clicks. The surface calls it whenever what is laid out on it changes size, whatever changed it. */
const boxSized = (): void => void (boxed && boxEl && barShown({ width: boxEl.offsetWidth, height: boxEl.offsetHeight }, false));
const surface: Surface | undefined = surfaceEl ? createSurface(surfaceEl, document.getElementById("sheet") as HTMLElement, reduce, boxSized) : undefined;
let shown: string | undefined;

/** When June leaves the screen for the call under way, and whether the hotkey has brought it back for one use. */
let quietFrom = 0;
let summoned = false;
const away = () => call !== undefined && !sending && !view.voice && !view.dictating && !summoned && Date.now() >= quietFrom;
/** Closes whatever is open. Set by the shell wiring. */
let leaveScreen: () => void = () => {};
/** How long after being told to leave a picture the hover comes back by itself, in milliseconds, when it is never told the picture is done. */
export const REVEAL_MS = 3000;
/** Takes the hover out of a picture June is taking right now, if it has come to show something to read. Set once the window is wired. */
let leaveIfRead: () => void = () => {};

/** Tells the bar what is true now. */
function showBar(): void {
  const gone = away();
  document.body.classList.toggle("away", gone);
  if (gone) leaveScreen();
  if (!bar) return;
  const voice = view.voice ? (view.voiceState === "speaking" || view.voiceState === "thinking" ? view.voiceState : "listening") : view.dictating ? "listening" : "";
  const turns = view.matters[view.current]?.turns ?? [];
  const turn = turns[turns.length - 1];
  const thinking = view.state === "asking";
  const acting = turn?.job !== undefined && isJobLive(turn.job.state);
  // A question waits until the call or the voice session is over.
  const ask = asked && !call && !voice && asked.id !== sending?.need.id ? asked : undefined;
  const said = voice === "speaking" ? turn?.a : voice === "listening" ? turn?.q : undefined;
  // An answer that came while the box was closed waits on the pill, under its question, until it is read.
  const answer = talking && !seen && !boxed && !thinking && !!turn?.a;
  // A live voice session's own words stay on the pill, ahead of a notice.
  const words = (voice ? said : (!sending && sent) || view.notice?.title) ?? (sending ? sending.need.line : thinking || voice === "thinking" ? turn?.q : (done || failed) && ended ? ended : ask ? needsNow()[0]?.line : answer || acting ? turn?.q : (jobs.find((j) => j.state === "running") ?? jobs.find((j) => j.state === "failed") ?? jobs.find((j) => j.state === "done"))?.title);
  const size = bar.show({ notice: view.notice !== undefined, voice, call, done, failed, words, jobs, ask, thinking, acting, answer, sending: sending !== undefined, told: sent !== "" && !voice, back: backTimer !== undefined, ready: barwork.toRead(items, page, pageSeen()) })
  // The open box showing what the lit dot is for means it has been seen. Words or a box that appear while June takes her picture leave at once.
  if (boxed && boxShowsToRead(boxNow())) markPageSeen();
  leaveIfRead();
  if (boxed && boxEl) return boxSized();
  if (barEl && barEl.dataset.state !== shown) {
    shown = barEl.dataset.state;
    surface?.enter(...barEl.children);
  }
  if (gone) return barShown({ width: 0, height: 0 }, true);
  barShown(size, barEl?.dataset.state === "rest");
}
/** Told the pill's size on every change, so the shell can move the clickable area with it. */
let barShown: (size: { width: number; height: number }, resting: boolean) => void = () => {};

/** What ended last, as the pill says it while its blocks show that. */
let ended = "";

/** Shows for a moment that a job ended. Input: its title, and whether it failed. */
function finished(title: string, broke: boolean): void {
  ended = title && `${broke ? "Stopped" : "Finished"}: ${title}`;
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
/** Whether the conversation's answer has been on screen in the open box. Closing the box then ends the conversation. */
let seen = false;
/** Why June could not do what was asked, said in the box until the next question or the box closing. */
let refused = "";
let refusedAt = 0;
/** That an answer or an approval has just gone out, said on the pill and in the box for SENT_MS and no longer. */
let sent = "";
const SENT_MS = 4000;
let sentTimer: ReturnType<typeof setTimeout> | undefined;

/** Says on the pill and in the box for a few seconds that something went out, or why it did not, so it is never read late in a box opened long after. */
function saySent(says: string, ms = SENT_MS): void {
  sent = says;
  // What could not be done before is over once something has gone out.
  refused = "";
  clearTimeout(sentTimer);
  sentTimer = setTimeout(() => {
    sent = "";
    drawBox();
  }, ms);
  drawBox(true);
}

/** The conversation's last turn as the box shows it: one line for the step under way, and no sign of a step that failed on the way to an answer. */
function talkNow(): Talk | undefined {
  const turns = view.matters[view.current]?.turns ?? [];
  const turn = turns[turns.length - 1];
  if (!talking || !turn) return undefined;
  // A step that failed is not what June is doing now.
  const step = [...(turn.steps ?? [])].reverse().find((s) => !s.error);
  const live = turn.job && isJobLive(turn.job.state) ? { paused: turn.job.state === "paused", question: turn.job.question ?? "" } : undefined;
  const sources = (turn.evidence ?? []).map((e) => ({ title: e.title, meta: e.meta, body: e.body ?? "" }));
  return { long: turns.length > 1 && view.conversationId !== undefined, q: turn.q, doing: step ? stepLabel(step.name, step.detail) : "Thinking", a: turn.a, failed: turn.failed === true, direct: turn.failed === true && typedUnder !== undefined, detail: turn.detail ?? "", sources, spend: turn.job?.spend ? costLine(turn.job.spend) : "", job: live };
}

/** The live voice session as the box shows it: the wave, the state word, and the last thing heard and said. */
function voiceNow(): Voice | undefined {
  if (!view.voice) return undefined;
  const turns = view.matters[view.current]?.turns ?? [];
  const turn = turns[turns.length - 1];
  return { state: voiceStateWord(view.voiceState), speaking: view.voiceState === "speaking", you: turn?.q ?? "", june: turn?.a ?? "" };
}
/** Whether the pointer is on the pill or the box. */
let over = false;
/** Whether the main mouse button is down on the window. */
let pressing = false;
/** The markup of the box as it is on screen, and what it was made from, which is what a press is about. */
let drawn = "";
let shownBox: Box | undefined;
/** The notices that came while the owner was at the box, oldest first. */
let waiting: Notice[] = [];

const fields = () => [...(boxEl?.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>("input, textarea") ?? [])];

/** Whether the owner is at the box, so that it must stay as it is. */
const busy = () => boxed && (mine() || (read && (over || fields().some((f) => f.value !== f.defaultValue))));

/** Shows the news that waited until the owner was done with the box, or at once when they have said they are done. */
function catchUp(now = false): void {
  if (!now && busy()) return;
  waiting = waiting.filter((n) => msLeft(n, Date.now()) !== 0);
  const notice = view.notice ? undefined : (waiting.find((n) => n.expires) ?? waiting[0]);
  waiting = waiting.filter((n) => n !== notice);
  if (notice) dispatch({ kind: "notice", notice });
  else drawBox();
}

function boxNow(): Box {
  const pressed = view.notice && noticeActionLine(view.notice, new Date());
  const running = jobs.filter((j) => j.state === "running").length;
  return boxModel({ notice: view.notice, pressed, needs: needsNow(), page, running, jobs, recording: call !== undefined, talk: talkNow(), voice: voiceNow(), refused, sent, held: waiting.length, down: down(), hint: view.dictating || view.hint ? placeholder(view) : "", canTalk: daemonUp });
}

/** The fields last drawn in the box. */
let lastFields: (HTMLInputElement | HTMLTextAreaElement)[] = [];

/** Posts to the daemon and gives the status and the answer's text, or status 0 when nothing answered. */
const posted = (path: string, body?: object): Promise<Posted> => post(path, body).then(async (r) => ({ status: r?.status ?? 0, text: (await r?.text().catch(() => "")) ?? "" }));

/** A prepared reply whose Send was pressed and can still be taken back. The wait lives in this window and nothing has gone to the daemon yet, so closing the window, a crash or a restart sends nothing and the reply is still there to send. */
let sending: { need: barwork.Need; text: string; undo: () => void } | undefined;
/** How long the pill offers the way back after "Open it", in milliseconds. */
const BACK_MS = 10 * 60_000;
let backTimer: ReturnType<typeof setTimeout> | undefined;

/** Offers the way back on the pill for a while, or takes it off. */
function offerBack(on: boolean): void {
  clearTimeout(backTimer);
  backTimer = on ? setTimeout(() => offerBack(false), BACK_MS) : undefined;
  showBar();
}

/** What needs the owner, without the reply that is on its way out. */
const needsNow = (): barwork.Need[] => barwork.needs(items, page).filter((n) => n.id !== sending?.need.id).map((n) => (n.review && refusals.get(n.id) === headOf(n) ? { ...n, refused: true } : n));

/** The reviews whose approval the daemon refused, by item, with the state of the pull request the review was of. Approving is not offered again until the daemon gives a review of another state. */
const refusals = new Map<string, string>();
const headOf = (n: barwork.Need): string => (n.review?.verdict as { head?: string } | undefined)?.head ?? "";

/** Folds the box into the pill, which counts the wait down and offers Undo, and sends the reply when the wait ends. */
function holdSend(need: barwork.Need, text: string): void {
  // One already on its way is not held any longer.
  if (sending) {
    sending.undo();
    void sendHeld();
  }
  // The wait and the rule that one press sends once are the same as the page's.
  const undo = hold(need.id, () => void sendHeld());
  if (!undo) return;
  sending = { need, text, undo };
  leaveScreen();
  showBar();
}

/** Sends the held reply, once. A reply the daemon no longer takes comes back in the box with the reason. */
async function sendHeld(): Promise<void> {
  const held = sending;
  if (!held) return;
  sending = undefined;
  // From here it cannot be taken back, so Undo goes before the reply does.
  showBar();
  // An approval is seen by others at once, so it waits and goes the same way as a reply.
  const review = held.need.review;
  const says = review ? await approve(review, posted).then((r) => {
    if (r.refused) refusals.set(held.need.id, headOf(held.need));
    return r.done ? (saySent(r.says), "") : r.says;
  }) : (await draftPress(held.need.id, "send", held.text)) !== undefined ? "" : "Could not do that. It may have changed.";
  if (!says) return closeAsk(held.need);
  showBox();
  await tryAgain(says);
}

/** Takes the held reply back: nothing is sent, and the box shows it again as it was when Send was pressed. */
function undoSend(): void {
  if (!sending) return;
  sending.undo();
  const { need, text } = sending;
  sending = undefined;
  if (text) items = items.map((r) => (r.id === need.id ? { ...r, draft: text } : r));
  showBar();
}

/** Whether words were in the field when a voice session folded the box away, so the box comes back with the keyboard when the session ends. */
let typedBeforeVoice = false;
/** Opens the box with the keyboard in its field. Set by the shell wiring. */
let resumeTyping: () => void = () => {};
/** The box as it stood when the words in the field were begun, which says what they are for: a step's missing fact, an answer, or June. */
let begun: Box | undefined;
/** Whether the box has the keyboard, by a press or the hotkey. */
let hasKeys = false;
/** The need drawn now, and until when clicks are ignored because another has just taken its place. */
let shownNeed: string | undefined;
let deafUntil = 0;
/** How often the box has been written, and how often when it was last pressed. */
let draws = 0;
let drawsAtPress = 0;
/** How long the box stays as tall as it was under the pointer after a press, in milliseconds. */
const TALL_MS = 1200;

/** What keeps its place in the box while the words above it change. */
const GLIDES = ["form", "[data-back]"];

/** Words that were given back to the field unsent, and the item in front when they were. */
let given: { need?: string; words: string } | undefined;

/** What a kept box says when another thing has come up behind what it shows. */
const ELSE_WAITS = "Something else waits.";

/** What a box is about: the item, or the words of a notice. */
const fronts = (b: Box) => b.question?.need?.id ?? b.question?.text ?? b.step?.item;

/** The running jobs as they are drawn in the box. */
let jobRows = "";

/** Whether the lines of the box were changed since it was last written whole. */
let patched = false;

/** Brings the lines of a kept box up to date without moving what is above them: its head when that only said how things stand, the running jobs, and one quiet line with how things stand now and a way to whatever else waits. Input: the box as drawn and as it would be drawn now. */
function refreshLines(was: Box, now: Box): void {
  if (!boxEl || was.talk || was.voice) return;
  patched = true;
  const rows = jobsHtml(now.jobs);
  if (rows !== jobRows) {
    const ids = () => [...boxEl.querySelectorAll<HTMLElement>("[data-halt]")].map((b) => b.dataset.halt).join();
    const before = ids();
    boxEl.querySelectorAll(":scope > .job").forEach((row) => row.remove());
    (boxEl.querySelector(":scope > p.quiet") ?? boxEl.querySelector("form"))?.insertAdjacentHTML("beforebegin", rows);
    // Only a Stop that is another job's now can take a press meant for the one before; a new line of the same job cannot.
    if (over && ids() !== before) deafUntil = Date.now() + DEAF_MS;
    jobRows = rows;
  }
  const other = fronts(now) !== undefined && fronts(now) !== fronts(was);
  const head = boxEl.querySelector(".head h1");
  if (head && !was.question && !was.step) head.textContent = other ? `${needsYou(Math.max(1, needsNow().length))}.` : now.lead;
  const more = other && (was.question || was.step) ? ELSE_WAITS : "";
  const says = [now.quiet, more].filter(Boolean).join(" ");
  let line = boxEl.querySelector<HTMLElement>(":scope > p.quiet");
  if (!says) return line?.remove();
  if (!line) {
    line = document.createElement("p");
    line.className = "quiet";
    line.setAttribute("role", "status");
    boxEl.querySelector("form")?.before(line);
  }
  if (line.textContent === says) return;
  line.textContent = says.slice(0, says.length - more.length);
  if (!more) return;
  const show = document.createElement("button");
  show.type = "button";
  show.dataset.else = "";
  show.textContent = more;
  line.append(show);
}

/** Writes the box when what it says changed. News waits while the owner is at the box, and `answer` marks what follows from their own press, which does not. */
function drawBox(answer = false): void {
  let tops: (number | undefined)[] = [];
  const now = boxNow();
  const html = boxEl ? boxHtml(now) : "";
  // How a step the owner pressed goes on is the answer to that press.
  const moved = !!shownBox?.step && shownBox.step.item === now.step?.item && shownBox.step.stage.at !== now.step.stage.at;
  // A box with nothing in front, no words in its field and no conversation holds nothing the owner could press or type under, so news shows in it at once, wherever the pointer is.
  const idle = !!shownBox && !shownBox.question && !shownBox.step && !shownBox.talk && !shownBox.voice && !fields().some((f) => f.value.trim());
  // Nothing changes between a button going down and coming up, or the press would have nothing to land on.
  const differs = html !== drawn || patched;
  // What is in front stays there while it still waits with the same question, wherever the pointer is, so nothing takes the place of what the owner is reading.
  const unchanged = (n: barwork.Need) => n.id === front && n.question === shownBox?.question?.need?.question && n.draft === shownBox.question.need.draft && n.review?.id === shownBox.question.need.review?.id;
  const front = shownBox && !shownBox.talk && !shownBox.voice ? (shownBox.question?.need?.id ?? shownBox.step?.item) : undefined;
  const stands = boxed && read && front !== undefined && !now.talk && !now.voice && !!(now.question?.need ?? now.step) && fronts(now) !== front && (needsNow().some(unchanged) || !!page?.parts?.some((p) => p.item === front && stepStage(p)));
  // A question that is no longer asked is not left standing: the same item's new one shows at once, and typed words stay in the field.
  const asksAnew = front !== undefined && now.question?.need?.id === front && now.question.need.question !== shownBox?.question?.need?.question;
  const kept = !!boxEl && differs && !answer && (pressing || stands || !(moved || asksAnew || idle || !busy()));
  // What is kept still never says what is no longer true.
  if (kept && shownBox && !pressing) refreshLines(shownBox, now);
  if (boxEl && differs && !kept) {
    // What has just come under the pointer is not what a press there was meant for.
    const pressable = (b: Box) => [b.question?.need?.id ?? b.question?.text, b.question?.need?.question, b.step?.item, ...(b.jobs ?? []).map((j) => j.id)].join();
    if (boxed && over && shownBox && pressable(now) !== pressable(shownBox)) deafUntil = Date.now() + DEAF_MS;
    // Voice has no fields, so the last ones are kept for their words until there are fields again.
    const old = fields().length ? fields() : lastFields;
    lastFields = old;
    const inside = boxEl.contains(document.activeElement);
    const focused = old.find((f) => f === document.activeElement);
    const active = focused?.tagName;
    const caret = focused ? [focused.selectionStart, focused.selectionEnd] : [];
    // The same answer keeps its open folds and its place when the box is written again.
    const same = shownBox?.talk?.a === now.talk?.a;
    const folds = [...boxEl.querySelectorAll("details")].map((d) => d.open);
    const place = boxEl.querySelector(".ans")?.scrollTop ?? 0;
    // Where the field and the last line are, so they can glide to their new places.
    tops = GLIDES.map((g) => boxEl.querySelector(g)?.getBoundingClientRect().top);
    shownBox = now;
    // Only new words fade in.
    boxEl.classList.toggle("same", same);
    boxEl.innerHTML = drawn = html;
    jobRows = jobsHtml(now.jobs);
    patched = false;
    if (same) boxEl.querySelectorAll("details").forEach((d, i) => (d.open = folds[i] ?? false));
    const ans = boxEl.querySelector(".ans");
    if (same && ans) ans.scrollTop = place;
    const need = boxEl.querySelector<HTMLElement>(".need")?.dataset.need;
    if (need && shownNeed && need !== shownNeed) deafUntil = Date.now() + DEAF_MS;
    for (const field of fields()) {
      const before = old.find((f) => f.tagName === field.tagName);
      // A reply belongs to its own question; the line for June stays.
      // A draft keeps only what the owner changed, so a newer one from June shows.
      if (before && (field.tagName === "INPUT" || (need === shownNeed && before.value !== before.defaultValue))) field.value = before.value;
      if (field.tagName === active) {
        field.focus();
        if (field.tagName === "INPUT") field.setSelectionRange(caret[0] ?? null, caret[1] ?? null);
      }
    }
    // Words that came back unsent belong to the item they were for, and go when another takes its place.
    if (given && given.need !== need) {
      const field = boxEl.querySelector("input");
      if (field?.value === given.words) field.value = "";
      given = undefined;
    }
    if (!now.voice) shownNeed = need;
    // A pressed button goes with the old markup, and a voice view has no field, so the line for June takes the keyboard the box has, and typed words and Escape still reach it.
    if ((inside || hasKeys) && !boxEl.contains(document.activeElement)) boxEl.querySelector("input")?.focus();
    draws++;
  }
  if (boxEl) fitDraft(boxEl);
  if (boxEl) endOfField(boxEl);
  const talk = boxed ? shownBox?.talk : undefined;
  if (talk?.a && !talk.job && view.state !== "asking") seen = true;
  showBar();
  // The dots are sized by now, so the new places are the real ones.
  GLIDES.forEach((g, i) => {
    const el = boxEl?.querySelector(g);
    const moved = (tops[i] ?? NaN) - (el?.getBoundingClientRect().top ?? NaN);
    if (boxed && !reduce && moved) el?.animate?.([{ translate: `0 ${moved}px` }, { translate: "0 0" }], { duration: 300, easing: "cubic-bezier(0.2, 0.9, 0.3, 1)" });
  });
}

/** Takes the newest question off the work list. */
function workChanged(headline: { ask: barwork.Ask | null }): void {
  void syncPage(headline.ask ?? null);
}

/** Reads June's page about the work list. A new question shows together with it, so the pill never puts an old name on it. */
async function syncPage(ask?: barwork.Ask | null): Promise<void> {
  const list = await workList();
  if (ask !== undefined) asked = ask ?? undefined;
  if (list) [page, items] = [list.page ?? null, list.items];
  drawBox();
}

/** Reads the work list, for a bar that has only just started listening. */
async function syncWork(): Promise<void> {
  const list = await workList();
  if (!list) return;
  jobs = barwork.jobsOn(list.items);
  [page, items] = [list.page ?? null, list.items];
  asked = list.headline.ask ?? undefined;
  drawBox();
  read = true;
}

/** Set by the shell wiring. */
let releaseKeyboard: () => void = () => {};

/** Says that a press did not take, after drawing the box again from fresh data. */
async function tryAgain(line: string): Promise<void> {
  refused = line;
  refusedAt = Date.now();
  await syncPage();
  drawBox(true);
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
  // A reply waits on the pill before it goes, so it can be taken back; a yes or a no goes at once.
  if (stored !== undefined && act === "send") return holdSend(need, text);
  if (stored !== undefined && (await draftPress(need.id, act as "yes" | "no", "")) !== undefined) return closeAsk(need);
  await tryAgain("Could not do that. It may have changed.");
}

/** Sends an answer to the job that asked, and closes the question once the daemon has it. */
async function answerAsk(ask: barwork.Need | undefined, text: string): Promise<boolean> {
  if (!ask || !(await jobAnswer(barwork.jobOf(ask), text, ask.question))) return false;
  closeAsk(ask);
  return true;
}

/** Takes a need off the list at once, then reads the list again. "Not now" is first told to the daemon, which keeps it for every window. */
function closeAsk(need: barwork.Need, later = false): void {
  if (page) page = { ...page, needs: page.needs?.filter((id) => id !== need.id) };
  drawBox(true);
  void Promise.resolve(later && post(`/work/${encodeURIComponent(need.id)}/mark`, { mark: "hidden" })).then(() => syncPage());
}

/** The view before anything has been asked: one placeholder matter. Input: none. Output: the view. */
function emptyView(): View {
  return {
    matters: [placeholderMatter()],
    current: 0,
    input: "",
    state: "empty",
    dictating: false,
    hint: "",
    voice: "",
    voiceState: "idle",
  };
}

/** Whether the local daemon answered the last health probe; decides if a question goes to it. Refreshed by connect() at start and every time the window is shown. */
let daemonUp = false;
/** Whether a probe has found June not running. Before the first probe nothing is known, so nothing is said. */
let probed = false;
const down = () => probed && !daemonUp && !mockMode;
let eventsStarted = false;

/** The daemon's id for the question this window asked. The /events stream carries every client's ask — the CLI and the main app window included — and each event names the ask it belongs to, so this is what tells one apart from another. Undefined until the POST /ask reply lands. */
let askId: string | undefined;
/** Whether an ask has been sent and not yet named by the daemon, and the events that came in the meantime. */
let askPending = false;
let asksSent = 0;
let early: DaemonEvent[] = [];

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
  // The shell's stream is up, for the first time or again after the daemon was away.
  if (ev.type === "connected") return void beforeShow();
  // June speaking first, which is nobody's answer and belongs to no session: taken before every filter below, all of which are about matching an event to something this window asked for.
  if (ev.type === "notice" && ev.notice) {
    if (ev.notice.action) waiting = waiting.filter((n) => nameOf(n) !== nameOf(ev.notice!));
    // One that asks for an answer in time is shown at once, and nothing takes its place. The card it covers comes back after it.
    if (!ev.notice.action && (view.notice?.expires || (busy() && !ev.notice.expires))) {
      waiting.push(ev.notice);
      // The Done line counts it.
      drawBox(mine());
    } else {
      if (ev.notice.expires && !ev.notice.action && view.notice && !view.notice.action) waiting.unshift(view.notice);
      dispatch({ kind: "notice", notice: ev.notice });
    }
    return;
  }
  if (ev.type === "code") {
    const job = JSON.parse(ev.detail ?? "{}");
    jobs = barwork.jobMoved(jobs, job);
    if (job.state === "failed" || job.state === "done") finished(barwork.titleOf(job.goal), job.state === "failed");
    // The box says how the jobs stand too, so it is drawn with the pill.
    drawBox();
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
  if (view.state !== "asking") return;
  // Until the daemon has named the ask, its events wait, so none of an earlier question lands on this one.
  if (ev.id && askPending) return void early.push(ev);
  if (ev.id && ev.id !== askId) return;
  dispatch({ kind: "daemonEvent", ev });
}

/** The last read of the token and the daemon's state, which a question waits for. */
let connecting: Promise<void> | undefined;

/** Re-reads the daemon's token (it changes on every daemon restart), probes it and opens the event stream once. Input: none. Output: nothing; leaves daemonUp set and the view rendered either way. This is everything the hotkey waits on before the window is shown, and the probe is the only call in it with a network round trip — what fills the card in (the matters, a live session) runs after the window is up, see hydrate. */
async function connect(): Promise<void> {
  try {
    setToken(await invoke<string>("ipc_token"));
  } catch {
    // Not inside Tauri, or the daemon has not written its token file yet; in the dev server the token can come from the query string instead.
    if (devToken) setToken(devToken);
  }
  const was = down();
  daemonUp = daemonUpAfter(await probe());
  probed = true;
  document.body.classList.toggle("down", down());
  if (daemonUp) {
    if (!eventsStarted) {
      eventsStarted = true;
      if (!shellEvents) events(onDaemonEvent);
    }
  }
  // Whether June is running is said at once, even over a field with text in it, which is kept.
  drawBox(was !== down());
}

/** Fills the card in from the daemon after the window is already up: the matters, and whatever live voice session the daemon is running. Input: none. Output: nothing, and nothing is awaited by the caller, since the hover must not wait on a read. */
function hydrate(): void {
  if (!daemonUp) return;
  void loadMatters().catch((e) => console.error("june: matters read failed", e));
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
  connecting = connect();
  await connecting;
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
  document.body.classList.add("boxed");
  dispatch({ kind: "type", value: q });
  dispatch({ kind: "enter" });
}

/** Reads the matters list from the daemon. Nothing on the window draws it yet; the reducer keeps it so a later screen can read it without another round trip. */
async function loadMatters(): Promise<void> {
  const rows = await matters();
  if (rows) dispatch({ kind: "mattersLoaded", rows });
}

/** What is on the owner's screen now, to go with a question. The window is named even when there is no text, so the model knows what to look at. Output: "" when June may not say or could not read it. */
async function onScreen(): Promise<string> {
  const now = await context();
  return now ? [[now.app, now.title].filter(Boolean).join(" · "), now.text].filter(Boolean).join("\n") : "";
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
  void tellOfNotice(n, act).then((r) => {
    if (!r?.ok) noticeFailed();
  });
}

/** Sends the daemon one press on a notice. "opened" and "dismissed" are done here already, and are sent for June to learn from. */
const tellOfNotice = (n: Notice, act: string) => post(`/notices/${encodeURIComponent(n.kind)}/${encodeURIComponent(n.id || "-")}/action`, { title: n.title, body: n.body, action: act });

/** Says in the box that a notice's button did not take. */
function noticeFailed(): void {
  refused = "Could not do that";
  drawBox(true);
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

/** The job on the turn on screen, if there is one. Input: none, reads the module's own view. Output: the job, or undefined. Used by the control buttons' click handlers, which are bound once per render and so cannot close over the turn a later render replaces. */
function currentJobView(): JobMeta | undefined {
  const turns = view.matters[view.current]?.turns ?? [];
  return turns[turns.length - 1]?.job;
}

/** Whether the box holds something of the owner's own: a conversation, a live voice session or a dictation. It stays open until they close it. */
const mine = () => talking || !!view.voice || view.dictating === true;
/** Opens the box. The shell wiring replaces this with one that also places the window. */
let showBox: () => void = () => {
  boxed = true;
  document.body.classList.add("boxed");
};

/** Applies one event to the view, redraws what it changed and runs its effect. */
export function dispatch(event: Parameters<typeof step>[1]): void {
  const before = view;
  const held = mine();
  const result = step(view, event);
  view = result.view;
  renderNotice(view);
  // Only the notice's own events restart its time.
  if (event.kind.startsWith("notice")) armNotice(view);
  if (result.effect?.kind === "close") hide();
  // Voice and dictation stay on the pill, so an open box folds into it; the box opens when there are dictated words to see.
  if (view.voice && !before.voice) {
    // A conversation on screen goes on after it, and so does half a question that was being typed.
    seen = false;
    typedBeforeVoice = hasKeys && !!boxEl?.querySelector("input")?.value.trim();
    hide();
  }
  if (before.voice && !view.voice && typedBeforeVoice) {
    typedBeforeVoice = false;
    resumeTyping();
  }
  if (event.kind === "dictated" && view.input) showBox();
  const field = boxEl?.querySelector("input");
  if (event.kind === "dictated" && field) field.value = view.input;
  // What has just ended leaves the box too, wherever the pointer is.
  if (event.kind !== "type") drawBox(held || mine());
  // Typed words go back in an empty field once, when June fails on them.
  const last = (v: typeof view) => v.matters[v.current]?.turns.slice(-1)[0];
  const typed = boxEl?.querySelector("input");
  if (typed && !typed.value && !last(before)?.failed && last(view)?.failed) typed.value = last(view)?.q ?? "";
  if (boxEl && view.voice) animateDots(boxEl, levels);
  if (result.effect?.kind === "openNotice") openNotice(result.effect.place, result.effect.id);
  if (result.effect?.kind === "noticeAct") actOnNotice(result.effect.notice, result.effect.act);
  if (result.effect?.kind === "ask") startAsk(result.effect.question, result.effect.conversation);
  if (result.effect?.kind === "startJob") startJob(result.effect.goal);
  if (result.effect?.kind === "answerJob") void jobAnswer(result.effect.id, result.effect.text);
  if (before.state !== "answered" && view.state === "answered") askNextDevQuestion();
}

/** What the box said when the owner typed the question about to be sent, and the work item they are talking about with its question, which stay through the follow-ups. */
let boxSays: Said = { text: "", item: "", question: "" };
/** The question without choices the owner typed under, which their words can still be sent to directly when June fails. */
let typedUnder: barwork.Need | undefined;

/** Sends the question that has just been put on the pending turn: to the daemon when it answered the last probe, to the mock script under ?mock=1, and otherwise straight to the offline sentence in the answer slot. Input: the question, and the conversation to append it to, or undefined to have the daemon open one (see askConversation). Output: nothing; the answer arrives later as daemon events. */
function startAsk(q: string, conversation: string | undefined): void {
  const m = view.matters[view.current];
  if (!m) return;
  if (daemonUp) {
    askId = undefined;
    askPending = true;
    early = [];
    const said = boxSays;
    boxSays = { ...said, text: "" };
    // Only the newest ask may name itself, so a late reply to an older one changes nothing.
    const sent = ++asksSent;
    // Read again for each question, since the box can stay open while the window behind it changes.
    void Promise.all([onScreen(), connecting])
      .then(([screen]) => ask(q, screen, conversation, said.text, said.item, said.question))
      .then((res) => {
        if (sent !== asksSent) return;
        askId = res.id;
        askPending = false;
        early.splice(0).filter((ev) => ev.id === askId).forEach(onDaemonEvent);
        // The daemon says which conversation it stored the question in. Writing it down here is the whole of the follow-up: the next question names it, and the daemon then puts the turns already in it in front of the model.
        if (res.conversationId)
          dispatch({ kind: "asked", conversationId: res.conversationId });
      })
      .catch(() => {
        if (sent !== asksSent) return;
        askPending = false;
        offline("June's daemon stopped answering, so I could not look this up.");
      });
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
  // An ask still under way must not write on the job's turn.
  askId = undefined;
  askPending = false;
  asksSent++;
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
  // A June that cannot be reached is not listening either.
  await voiceStop().catch((e) => console.error("june: could not stop voice", e));
  dispatch({ kind: "voiceOff" });
}

/** Puts one sentence in the answer slot and moves the view to answered, for the cases where nothing was asked of the daemon at all. Input: the sentence. Output: nothing. */
function offline(text: string): void {
  // With no question waiting the sentence is said in the box, and no turn is touched.
  if (view.state !== "asking") {
    refused = text;
    showBox();
    return drawBox(true);
  }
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
    // A key typed into a reply being drafted belongs to it.
    if ((e.target as HTMLElement | null)?.matches?.("textarea")) return;
    if (e.code === "Space" && e.shiftKey) {
      e.preventDefault();
      void toggleVoice();
      return;
    }
    // A button is pressed with Space, and a space in an answer to a question is typed.
    if ((e.target as HTMLElement | null)?.closest?.("button") || shownBox?.answers) return;
    const value = boxEl?.querySelector("input")?.value ?? "";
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

// Tauri wiring; harmless in a plain browser.
/** Hides the OS window. Replaced by the real one below when this page is running inside Tauri. */
let hide: () => void = () => {};
/** How wide the hover is, in logical pixels: the width of the ask card. */
const HOVER_WIDTH = 720;
/** The room the window keeps above the pill and for its shadow. */
const BAR_MARGIN = 32;
/** The room beside the open box for its shadow, both sides together. */
const BOX_GUTTER = 36;
/** The smallest height a press can be aimed at. */
const MIN_TARGET = 32;
/** What the Tauri shell hands this module: the window itself, the desktop the placement reads, the one focus request, and a way to hear the toggle hotkey. Passed in rather than reached for, so the show, the bar and the sizing can all be driven from a fake — under jsdom getCurrentWindow() throws, and everything wired up below it was unreachable from any test. */
export interface Shell {
  win: WinLike;
  raise: () => Promise<void>;
  /** Gives the keyboard back to the window that had it before `raise`. */
  release?: () => Promise<void>;
  /** Notes the window that has the keyboard and says whether there is one, and brings it to the front again. */
  remember?: () => Promise<boolean>;
  back?: () => Promise<void>;
  onToggle: (run: () => void) => void;
  /** Called when the pointer leaves the window, which the page itself is not always told. Optional: without it only the page's own pointerleave counts. */
  onLeft?: (run: () => void) => void;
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
  const { win } = shell;
  shellEvents = shell.onDaemonEvent !== undefined;
  shell.onDaemonEvent?.(onDaemonEvent);
  releaseKeyboard = () => void shell.release?.().catch((e) => console.error("june: could not give the keyboard back", e));
  /** Whether this system can pass clicks through part of a window. If it can, one window is placed once and never hidden, moved or resized, and the bar and the card are both drawn in it. If it cannot, the window is only as big as the pill or the card, and is hidden while there is nothing to show. */
  let passes = false;
  let placed = "";
  /** The window being sized and shown where it is not always up, which a raise waits for. */
  let showing: Promise<unknown> = Promise.resolve();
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
    showing = (async () => {
      if (resting) return win.hide();
      // The open box keeps the room its shadow falls in.
      await place(pill.width + (boxed ? BOX_GUTTER : 0), pill.height + BAR_MARGIN + (boxed ? BOX_GUTTER / 2 : 0));
      await win.show();
    })().catch((e) => console.error("june: showing the bar failed", e));
  };

  // The daemon takes the hover off the screen for the moment it photographs the screen, and puts it back only if it was up in the first place. Nothing else about the window changes: no re-placing, no re-sizing, so it comes back where it was rather than where it would be opened.
  let concealed = false;
  let picturing = false;
  let overdue: ReturnType<typeof setTimeout> | undefined;
  const pictured = (hiding: boolean) => {
    clearTimeout(overdue);
    picturing = hiding;
    stepOut(hiding);
    // A picture whose end is never told must not keep the hover away.
    if (hiding) overdue = setTimeout(() => pictured(false), REVEAL_MS);
  };
  shell.onConceal?.(pictured);
  leaveIfRead = () => picturing && stepOut(true);
  const stepOut = (hiding: boolean) => {
    // A pill of dots has nothing a picture could read, so it stays; only the open box or a pill with any text leaves.
    const reading = leavesPicture(boxed, barEl?.querySelector(".say")?.textContent ?? "");
    // Where clicks pass the window stays mapped and only goes transparent.
    if (passes) {
      // It is gone at once and comes back softly.
      document.body.style.transition = hiding ? "" : "opacity 150ms";
      document.body.style.opacity = hiding && reading ? "0" : "";
      return;
    }
    void (async () => {
      if (hiding) {
        if (!reading || concealed || !(await win.isVisible())) return;
        concealed = true;
        await win.hide();
        return;
      }
      if (!concealed) return;
      concealed = false;
      await win.show();
    })().catch((e) => console.error("june: could not step out of the picture", e));
  };

  // The desktop hotkey signals the Rust side, which emits an event the shell passes on here; showing and hiding from here keeps every window call on the main loop.
  let ready: Promise<void> = Promise.resolve();
  // The box: the pill grown, for one-press answers. It takes the keyboard only when pressed or opened by the hotkey.
  let held = false;
  let pointerY = 0;
  let opening: ReturnType<typeof setTimeout> | undefined;
  let closing: ReturnType<typeof setTimeout> | undefined;
  let lettingGo: ReturnType<typeof setTimeout> | undefined;
  const takeKeys = async (): Promise<void> => {
    if (hasKeys) return;
    hasKeys = held = true;
    // The window takes the keyboard at once, so the first keys land in the field; the daemon's state is read beside it.
    void beforeShow();
    await showing;
    if (!hasKeys) return;
    await shell.raise();
    if (!hasKeys) return shell.release?.();
    if (!boxEl?.contains(document.activeElement)) boxEl?.querySelector("input")?.focus();
  };
  const openBox = (keys: boolean): void => {
    boxed = true;
    // What could not be done a while ago is not about what the box shows now.
    if (Date.now() - refusedAt > 2 * SENT_MS) refused = "";
    offerBack(false);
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
    closeBox(true);
    openNotice("work", id);
  };
  /** Closes the box. `handing` means the main window is about to take the keyboard, so it is not given back to the window that had it before. */
  const closeBox = (handing = false): void => {
    if (!boxed) return;
    // A window that is hidden or shrinks away from the pointer hears of no leaving.
    boxed = held = summoned = over = pressing = leftPressing = false;
    begun = undefined;
    // A conversation that was read is over; one June still owes an answer to stays.
    if (seen) talking = seen = false;
    refused = sent = "";
    clearTimeout(closing);
    if (boxEl) boxEl.style.minHeight = "";
    (document.activeElement as HTMLElement | null)?.blur?.();
    if (hasKeys && !handing) releaseKeyboard();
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
    // A pointer that stays opens the pill only when something on it waits for the owner; otherwise it takes a press or the hotkey.
    if (!boxed && WAITS.includes(barEl?.dataset.state ?? "")) opening = setTimeout(() => openBox(false), HOVER_OPEN_MS);
  });
  // The main mouse button held, as when text is selected by dragging out of the box, keeps the box; the leaving counts at the release if the pointer is outside then.
  let leftPressing = false;
  window.addEventListener("pointerdown", (e) => void (e.button === 0 && (pressing = true)), true);
  // Dragging words already selected would become the system's own drag, which ends the press without saying so. Nothing here is there to be dragged.
  window.addEventListener("dragstart", (e) => e.preventDefault(), true);
  /** Ends the press. Input: where the pointer is, when that is known. A leaving that came during the press counts now unless the pointer is over the box. */
  let seenAt: { clientX: number; clientY: number } | undefined;
  const released = (e?: Partial<{ clientX: number; clientY: number }>) => {
    // An ending that carries no position, as of a native drag, goes by where the pointer was last seen, so a box it has come back to does not fold under it.
    const at = typeof e?.clientX === "number" && typeof e.clientY === "number" ? { clientX: e.clientX, clientY: e.clientY } : seenAt;
    if (!pressing) return;
    pressing = false;
    // News that came during the press shows once its click has been handled.
    setTimeout(drawBox);
    if (!leftPressing) return;
    leftPressing = false;
    const r = surfaceEl?.getBoundingClientRect();
    if (!at || !r || at.clientX < r.left || at.clientX > r.right || at.clientY < r.top || at.clientY > r.bottom) left();
  };
  // A press can end without its release being told here, so everything that shows it is over ends it, and the box never stays stuck open.
  window.addEventListener("pointerup", (e) => void (e.button === 0 && released(e)), true);
  window.addEventListener("pointermove", (e) => void ((seenAt = e), e.buttons === 0 && released(e)), true);
  window.addEventListener("pointercancel", (e) => released(e), true);
  // A right click brings the browser's own menu only on a text field; anywhere else it would be a menu about a page there is none of.
  window.addEventListener("contextmenu", (e) => ((e.target as HTMLElement | null)?.closest?.("input, textarea") || e.preventDefault(), released(e)), true);
  // The pointer coming back over the box during the press takes the leaving back.
  surfaceEl?.addEventListener("pointerenter", () => void (leftPressing = false));
  window.addEventListener("blur", () => released());
  const left = () => {
    if (pressing) return void ((leftPressing = true), (seenAt = undefined));
    dispatch({ kind: "noticeRelease" });
    // The page and the shell may both tell of the same leaving.
    if (!over) return;
    over = false;
    clearTimeout(opening);
    if (boxEl) boxEl.style.minHeight = "";
    catchUp();
    // A conversation stays open when the pointer drifts off.
    closing = setTimeout(() => held || mine() || closeBox(), HOVER_CLOSE_MS);
  };
  surfaceEl?.addEventListener("pointerleave", left);
  shell.onLeft?.(left);
  surfaceEl?.addEventListener("pointermove", (e) => {
    pointerY = e.clientY - surfaceEl.getBoundingClientRect().top;
  });
  window.addEventListener("blur", () => {
    held = hasKeys = false;
    if (!over && !mine()) closeBox();
  });
  boxEl?.addEventListener("pointerdown", (e) => {
    if ((e.target as HTMLElement).closest("input, textarea")) void takeKeys();
  });
  // The mouse never gives a button the keyboard, so a space typed after a press cannot press what has come up in its place.
  boxEl?.addEventListener("mousedown", (e) => {
    // The second press of a double click selects no word in what has just come up either.
    if ((e.target as HTMLElement).closest("button, summary") || (e.detail > 1 && draws !== drawsAtPress)) e.preventDefault();
  });
  boxEl?.addEventListener("input", (e) => {
    // What the words are for is settled at the first key: the box as it stood then.
    const field = e.target as HTMLInputElement;
    if (field.matches("input")) begun = field.value ? (begun ?? shownBox ?? boxNow()) : undefined;
    held = true;
    endOfField(boxEl);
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
    // A press on plain words takes the keyboard off the field, so it goes back there, unless words were selected to copy.
    if (boxed && !boxEl.contains(document.activeElement) && (getSelection()?.isCollapsed ?? true)) boxEl.querySelector("input")?.focus();
    const button = t.closest("button");
    const { question, step } = shownBox ?? boxNow();
    // A press on a question that has only just taken another's place is not meant for it, and neither is the second press of a double click when the first one changed what is under the pointer.
    if ((t.closest(".need, .job") && Date.now() < deafUntil) || (e.detail > 1 && draws !== drawsAtPress)) return;
    drawsAtPress = draws;
    // What could not be done was said about the last press.
    if (button) refused = sent = "";
    // The box keeps its height under the pointer while an answer changes what is in it, until the pointer leaves or, with no button under it, for a moment.
    boxEl.style.minHeight = over ? `${pointerY + 22}px` : "";
    clearTimeout(lettingGo);
    lettingGo = setTimeout(() => boxEl.querySelector("button:hover") || (boxEl.style.minHeight = ""), TALL_MS);
    if (button?.matches("[data-voice]")) return void toggleVoice();
    if (button?.matches("[data-hush]")) return void stopVoice();
    if (button?.matches("[data-window]")) {
      // The whole conversation goes on in the main window, in the same thread.
      const thread = view.conversationId ?? "";
      talking = false;
      closeBox(true);
      return openNotice("chats", thread);
    }
    if (button?.matches("[data-back]")) {
      talking = false;
      drawBox(true);
      return catchUp(true);
    }
    if (button?.matches("[data-retry]")) {
      // The same words again, so they can still go straight to the job they were typed under.
      const need = typedUnder;
      ask(shownBox?.talk?.q ?? "", false);
      typedUnder = need;
      return;
    }
    if (button?.matches("[data-direct]")) {
      // One press sends once: the button and the words go at once, and come back only if the job did not take them.
      const need = typedUnder;
      if (!need) return;
      const words = shownBox?.talk?.q ?? "";
      const field = boxEl.querySelector("input");
      typedUnder = undefined;
      talking = false;
      if (field) field.value = "";
      return void answerAsk(need, words).then(async (sent) => {
        if (sent) return;
        typedUnder = need;
        talking = true;
        await tryAgain("Could not send. Try again.");
        giveBack(words);
      });
    }
    const job = currentJobView();
    if (button?.matches("[data-else]")) {
      // Words that came back unsent go with the item they were for, so they are said once more.
      const unsent = given && boxEl.querySelector("input")?.value === given.words ? given.words : "";
      if (unsent) refused = `Could not send: ${unsent}`;
      return drawBox(true);
    }
    if (button?.dataset.halt) return void jobStop(button.dataset.halt);
    if (button?.dataset.job === "stop" && job) return void jobStop(job.id);
    if (button?.dataset.job === "pause" && job) return void actPauseResume(job.id, job.state !== "paused");
    // The place at the end of the field sends what is typed, and opens the whole list when nothing is.
    if (button?.matches(".more")) return boxEl.querySelector("input")?.value.trim() ? boxEl.querySelector("form")?.requestSubmit() : showInApp("");
    if (button?.matches("[data-stop]")) {
      button.disabled = true;
      return void meetingStop().then((ok) => void (ok || tryAgain("Could not stop the recording.")));
    }
    if (button?.dataset.step && step) {
      button.disabled = true;
      const act = button.dataset.step;
      void boxStep(act, step.item, step.stage).then(async (ok) => {
        if (!ok) return tryAgain("June could not do that.");
        if (act === "copy") return void (button.textContent = "Copied");
        await syncPage();
        drawBox(true);
      });
      // A press shows at once.
      return drawBox();
    }
    const act = button?.dataset.act;
    if (question && !question.need && view.notice && (act !== undefined || t.closest(".need"))) {
      const { notice } = view;
      // The pointer is on the box, and a held notice ignores noticeGone.
      dispatch({ kind: "noticeRelease" });
      if (act === "open" && notice.kind === "card") actOnNotice(notice, act);
      else if (act === undefined || act === "open" || act === "default") tellOfNotice(notice, "opened");
      if (act === "dismiss") tellOfNotice(notice, "dismissed");
      dispatch(act === "dismiss" ? { kind: "noticeGone" } : act ? { kind: "noticeAct", act } : { kind: "noticeClick" });
      if (!view.notice) closeNotice(notice);
      if (act === undefined || act === "open") closeBox();
      return;
    }
    const need = question?.need;
    if (!need || act === undefined) return;
    const words = replyOf(act);
    if (act === "") closeAsk(need, true);
    else if (act === "approve") holdSend(need, "");
    else if (act === "link") void post("/open", { url: need.review?.url ?? need.pr ?? "" });
    else if (act === "copy") {
      // Only a text that is there is copied, and only then does the button say so.
      const text = (boxEl.querySelector("textarea")?.value ?? question?.draft ?? "").trim();
      if (!text) return void tryAgain("There is no note to copy.");
      void navigator.clipboard.writeText(text).then(() => void (button!.textContent = "Copied"), () => tryAgain("Could not copy."));
    }
    else if (act === "open") void openSession(need);
    else if (act === "allow") void sayTo(need, "", false, allow(need, posted));
    else if (need.source === "draft") void pressDraft(need, act, boxEl.querySelector("textarea")?.value ?? "");
    else if (words !== undefined && need.source === "session") void sayTo(need, words);
    else if (words !== undefined) void answerAsk(need, words).then((took) => void (took || tryAgain("Could not send. Try again.")));
  });
  /** Sends an answer into a session, or follows the one already going. The words go back to the field when nothing was sent, and not when June cannot tell whether they arrived. */
  const sayTo = async (need: barwork.Need, words: string, typed = false, going = say(need, words, posted)): Promise<void> => {
    const r = await going;
    if (r.done) {
      closeAsk(need);
      return saySent(r.says);
    }
    // The session may come to the front and cover the box, so the pill says why nothing went too, long enough to read.
    saySent(r.says, 2 * SENT_MS);
    await tryAgain(r.says);
    if (typed && r.back) giveBack(words, need.id);
  };
  /** Brings a session to the front, with the way back on the pill. */
  const openSession = async (need: barwork.Need): Promise<void> => {
    const known = await shell.remember?.();
    const r = await post(`/work/${encodeURIComponent(need.id)}/open`);
    if (!r?.ok) return tryAgain(r?.status === 409 ? `It is open in a terminal in ${need.dir.split("/").pop()}, and June could not bring that window forward.` : "Could not open it.");
    closeAsk(need);
    offerBack(known === true);
  };
  /** Asks June in the box, where the answer is written under the question. */
  const ask = (text: string, fresh: boolean): void => {
    if (!text || !boxEl) return;
    // With June not running the question stays in the field while she is looked for again.
    if (down()) return void connect();
    const input = boxEl.querySelector("input");
    if (input) input.value = "";
    const box = shownBox ?? boxNow();
    if (!box.talk) boxSays = boxSaid(box);
    // Only words typed directly under a job's question, with or without choices, can still go to that job.
    typedUnder = !box.talk && box.question?.need?.asks ? box.question.need : undefined;
    talking = true;
    seen = false;
    refused = sent = "";
    // A card that is up makes way for the answer and comes back when they are done.
    if (view.notice) {
      waiting.unshift(view.notice);
      dispatch({ kind: "noticeRelease" });
      dispatch({ kind: "noticeGone" });
    }
    dispatch({ kind: "type", value: text });
    dispatch({ kind: "enter", fresh });
  };
  /** Puts words that were not taken back in the field, in front of anything typed since, so neither is lost. */
  const giveBack = (words: string, under?: string): void => {
    const field = boxEl?.querySelector("input");
    if (!field) return;
    // Words for an item that is no longer the one in front are not put under another, but said once more so they are not lost.
    if (under !== undefined && under !== shownNeed) return void tryAgain(`Could not send: ${words}`);
    field.value = field.value.trim() ? `${words} ${field.value}` : words;
    given = { need: shownNeed, words: field.value };
  };
  boxEl?.addEventListener("submit", (e) => {
    e.preventDefault();
    const input = boxEl.querySelector("input") as HTMLInputElement;
    const text = input.value.trim();
    if (!text || (down() && (void connect(), true))) return;
    input.value = "";
    // The keyboard is in use, so there is no pointer to keep the box under.
    boxEl.style.minHeight = "";
    // Under a job's question the field is the answer, so the words go straight to the job with the question that was shown, and come back when it does not take them.
    // Words go only to the thing they were begun under while it is still the one in front; otherwise nothing is sent, they come back, and from here they are for what is in front now.
    // The list can move on while the owner types, so what is drawn counts, and the list only while a card covers it.
    const front = shownBox?.question?.need?.id ?? shownBox?.step?.item ?? needsNow()[0]?.id ?? page?.parts?.find((p) => stepStage(p))?.item;
    const under = begun?.question?.need?.id ?? begun?.step?.item;
    if (under && under !== front) {
      return void tryAgain(NOT_IN_FRONT).then(() => {
        giveBack(text);
        begun = shownBox;
      });
    }
    const { talk, answers, question, step } = begun ?? shownBox ?? boxNow();
    begun = undefined;
    // Under a step that lacks something the words are what was missing: the step runs again with them, in the same place.
    if (!talk && step && stageLacks(step.stage)) {
      return void stepTell(step.item, step.stage.ready, text, posted).then(async (says) => {
        await tryAgain(says);
        if (says) giveBack(text);
      });
    }
    if (!talk && answers && question?.need?.source === "session") return void sayTo(question.need, text, true);
    if (!talk && answers && question?.need) {
      const { need } = question;
      const target = need.id;
      return void answerAsk(need, text).then(async (took) => {
        if (took) return saySent(sentTo(need, text));
        await syncPage();
        const asks = needsNow().find((n) => n.id === target)?.question;
        await tryAgain(asks === question.need?.question ? "Could not send. Try again." : "It is not asking that any more, so nothing was sent.");
        giveBack(text, target);
      });
    }
    // Anything else typed goes to June, who passes on only a real answer to a waiting question; the buttons answer it directly.
    ask(text, false);
  });
  leaveScreen = hide = closeBox;
  showBox = () => void (boxed || openBox(false));
  resumeTyping = () => (boxed ? void takeKeys() : openBox(true));
  const hotkey = (): void => {
    if (boxed) return closeBox();
    summoned = call !== undefined;
    openBox(true);
  };
  const toggle = (): void => void ready.then(hotkey).catch((e) => console.error("june: the toggle failed", e));
  shell.onToggle(toggle);
  // GTK can hand the whole window back to the pointer on a resize, so the clickable area is sent again.
  window.addEventListener("resize", () => {
    if (passes) void place(HOVER_WIDTH);
    showBar();
  });
  // A press on the pill opens the box, the same as the hotkey.
  barEl?.addEventListener("click", (e) => {
    // The pill's one Stop ends what the pill shows: the voice session, the dictation or the recording.
    if ((e.target as HTMLElement).closest(".back")) {
      offerBack(false);
      return void shell.back?.();
    }
    if ((e.target as HTMLElement).closest(".undo")) {
      undoSend();
      return openBox(true);
    }
    if ((e.target as HTMLElement).closest(".stop")) void (view.voice ? stopVoice() : view.dictating ? endDictation() : meetingStop());
    else openBox(true);
  });
  // The resting pill's target is taller than the surface, so a press just outside it is a press on the pill.
  document.addEventListener("click", (e) => {
    if (e.target === document.body && barEl?.dataset.state === "rest") openBox(true);
  });
  const bar = shell.bar;
  if (bar)
    ready = (async () => {
      passes = await bar.clickable([0, 0, 1, 1]);
      if (passes) await place(HOVER_WIDTH);
      showBar();
      if (passes) await win.show();
    })().catch((e) => console.error("june: showing the bar failed", e));
}

try {
  const win = getCurrentWindow();
  wireWindow({
    win,
    raise: () => invoke("raise"),
    release: () => invoke("release"),
    remember: () => invoke("remember"),
    back: () => invoke("back"),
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
    onLeft: (run) => {
      void listen("june://left", run).catch((e) => console.error("june: the leaving listener would not attach", e));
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
// The main window showing the page puts the pill's lit dot out here too.
window.addEventListener("storage", (e) => e.key === SEEN_KEY && showBar());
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
  if (devBar === "send") sending = { need: { id: "draft:1", line: "Tell Tomas that Thursday still works", about: "", title: "", question: "", dir: "", asks: false }, text: "", undo: () => {} };
  if (devBar === "ask") asked = { id: "job:a", title: "Fix the login bug", question: "The login fix works, but it changes the database. Ship it?", dir: "/home/me/june" };
  if (devBar === "notice") view = { ...view, notice: { title: "The login fix works, but it changes the database.", body: "Ship it now, or hold it for review.", place: "", id: "", kind: "brief", actions: [{ key: "default", label: "Open" }, { key: "hour", label: "In an hour" }] } };
}
drawBox();
showBar();
