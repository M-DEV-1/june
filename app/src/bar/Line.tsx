/** June's one line at the top of the screen: her face and what is going on while it is closed, the line to type on while it is open, and the talk while she listens. */

import { useEffect, useRef, useState, type ReactNode } from "react";
import { shallowEqual } from "react-redux";

import { DEAF_MS } from "../box";
import { face, type JuneState } from "../shared/faces";
import { YOUR_REPLY } from "../actions";
import { TELL } from "../step";
import { still, useHover, useRun, useTall } from "./hooks";
import { continueInJune, open, setUpTalking, takeKeys } from "./june";
import { again, goBack, letGo, stopCall, stopJob, submit, type, undo } from "./sending";
import { selectLine, selectPlace, type Line as Says } from "./shown";
import { answered, h, lastTurn } from "./store";
import { endDictation, sound, stopVoice, toggleVoice } from "./talking";
import { Talk } from "./talk";

/** The shortest and longest time between two blinks of a June at rest, and how long one takes, in milliseconds. */
const BLINK_EVERY_MS = [16000, 25000];
const BLINK_MS = 120;

/** June's face: the first of each state, but the second for a recording, whose first is too fine to read at this size. At rest it blinks now and then, and nothing else on the bar moves. */
function Face({ state, rests = false }: { state: JuneState; rests?: boolean }) {
  const [blink, setBlink] = useState(false);
  useEffect(() => {
    if (!rests || still) return;
    const [least, most] = BLINK_EVERY_MS;
    const timer = setTimeout(() => setBlink(!blink), blink ? BLINK_MS : least + Math.random() * (most - least));
    return () => clearTimeout(timer);
  }, [rests, blink]);
  return <span className="face" aria-hidden="true">{rests && blink ? face("asleep") : face(state, state === "recording" ? 1 : 0)}</span>;
}

/** A running time as minutes and seconds. */
export function elapsed(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}
function Clock({ since }: { since: number }) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  return <span className="clock">{elapsed(now - since)}</span>;
}

/** Lets no press through for a moment after what stood here has changed. Input: everything a press here acts on, as the owner sees it, or nothing while there is nothing to press. */
export function Deaf({ on, children }: { on: unknown; children: ReactNode }) {
  const id = on ? JSON.stringify(on) : "";
  // `gone` is when something last stood here, since what comes right after it takes its place too.
  const now = useRef({ id, since: 0, gone: 0 });
  if (now.current.id !== id) {
    const { id: was, gone } = now.current;
    now.current = { id, since: was || Date.now() - gone < DEAF_MS ? Date.now() : 0, gone: was ? Date.now() : gone };
  }
  return <div onClickCapture={(e) => Date.now() - now.current.since < DEAF_MS && (e.preventDefault(), e.stopPropagation())}>{children}</div>;
}

/** The way to take back what waits to go, and one dot for each second left. */
export function Held() {
  const run = useRun();
  return (
    <>
      <span className="count" aria-hidden="true"><i /><i /><i /></span>
      <button
        type="button"
        className="well"
        // It is taken back from the moment it is pressed down, however long the button is held.
        onPointerDown={(e) => e.button === 0 && run(h.grasped())}
        onKeyDown={(e) => e.key === " " && run(h.grasped())}
        onBlur={() => run(letGo())}
        onClick={(e) => (e.stopPropagation(), run(undo()))}
      >
        Undo
      </button>
    </>
  );
}

/** What waits to go, on a row of its own where the line is taken. */
export function Going() {
  const says = useHover((s) => s.sending?.says);
  return says && <p className="told"><span dir="auto">{says}</span><Held /></p>;
}

/** One dot for each job June has under way. */
function JobDots() {
  const jobs = useHover((s) => s.jobs);
  return <span className="jobs" role="img" aria-label={`${jobs.length} ${jobs.length === 1 ? "job" : "jobs"}`}>{jobs.slice(0, 8).map((j) => <i key={j.id} className={j.state} />)}</span>;
}

function Closed({ line }: { line: Says }) {
  const run = useRun();
  const call = useHover((s) => s.call);
  const job = useHover((s) => lastTurn(s)?.job);
  const back = useHover((s) => s.back);
  const trouble = useHover((s) => s.trouble ?? s.unsent[s.unsent.length - 1]);
  const sending = useHover((s) => s.sending?.at);
  const { id, words } = line;
  const press = (label: string, look: string, does: () => unknown, name = label) => <button type="button" className={look} aria-label={name} onClick={(e) => (e.stopPropagation(), does())}>{label}</button>;
  const stops = (id === "acting" || id === "thinking") && job;
  const wayBack = back && id !== "sending";
  return (
    <>
      <button type="button" className="june" aria-label={words ? `Open June. ${words}` : "Open June"}>
        <Face state={line.face} rests={id === "rest" || id === "jobs"} />
        {line.lamp && <i className={`lamp ${line.lamp}`} />}
        {id === "jobs" && <JobDots />}
        {words && <span className={line.mute ? "words mute" : "words"} dir="auto">{words}</span>}
        {line.more > 0 && <span className="mute">+{line.more}</span>}
      </button>
      <span className="sr" role="status">{words}</span>
      {id === "record" && call && <Clock since={call.startedAt} />}
      <Deaf on={(sending && [sending]) || (id === "record" && [id]) || (stops && [stops.id]) || (id === "trouble" && [trouble]) || (wayBack && [back])}>
        {sending && <Held />}
        {id === "record" && press("Stop", "quiet", () => run(stopCall()), "Stop recording")}
        {stops && press("Stop", "quiet", () => run(stopJob(stops.id)), "Stop what June is doing")}
        {id === "trouble" && trouble?.again && press("Try again", "well", () => run(again(trouble)))}
        {wayBack && press("Back", "well", () => run(goBack()), "Back to the window before")}
      </Deaf>
    </>
  );
}

/** The line to type on. What is typed goes to June unless the line names somebody else. */
function Field() {
  const run = useRun();
  const { input, hint, asking, talking, read, failed, question, keys, down, canTalk, thread, waits } = useHover((s) => {
    const turn = lastTurn(s);
    return { input: s.view.input, hint: s.view.hint, asking: s.view.state === "asking", talking: s.talking, read: answered(s), failed: s.talking && turn?.failed, question: s.talking && !!turn?.job?.question, keys: s.keys, down: s.up === false, canTalk: s.canTalk, thread: s.view.conversationId, waits: selectPlace(s).of > 0 };
  }, shallowEqual);
  const to = useHover((s) => s.to);
  const box = useTall(input);
  useEffect(() => {
    if (keys) box.current?.focus();
  }, [keys, box]);
  const name = to?.name ?? "June";
  const says = hint || (down ? "June stopped." : question ? "Your answer" : to ? ("step" in to ? TELL : YOUR_REPLY) : asking ? "Ask something else" : talking ? "Ask a follow-up" : "Ask or tell June");
  // The place at the end of the line says who gets the words, and what else can be done while there are none.
  const end: [string, () => unknown] | undefined = down || hint ? undefined : input || to ? [to ? "Enter sends" : "Enter sends to June", () => run(submit())] : asking ? undefined : read && !failed && thread ? ["Continue in June", () => run(continueInJune())] : canTalk === false ? ["Set up talking", () => run(setUpTalking())] : ["Shift+Space to talk", () => run(toggleVoice())];
  return (
    <>
      <Face state={down ? "asleep" : asking ? "thinking" : failed || hint ? "refused" : read ? "speaking" : waits ? "noticed" : "watching"} />
      {to && <span className="to" dir="auto">To {to.name}:</span>}
      <textarea
        ref={box}
        rows={1}
        dir="auto"
        autoComplete="off"
        aria-label={`To ${name}`}
        placeholder={says}
        value={input}
        onPointerDown={() => void run(takeKeys())}
        onChange={(e) => run(type(e.target.value))}
        onKeyDown={(e) => {
          // A key still held down from the button that gave the words back sends nothing.
          if (e.nativeEvent.isComposing || (e.key === "Enter" && e.repeat)) return;
          // Ctrl+Enter asks June in a fresh conversation, whoever the line is for.
          if (e.key === "Enter") run(submit(e.ctrlKey));
          else if (e.key === "Backspace" && !input && to) run(h.aimed(undefined));
          else return;
          e.preventDefault();
        }}
      />
      {end && <button type="button" className="quiet end" tabIndex={-1} onClick={end[1]}>{end[0]}</button>}
    </>
  );
}

/** Feeds the talk from the store. A dictation is heard in the same place, with nobody at its other end. */
function Talks() {
  const run = useRun();
  const talking = useHover((s) => {
    const { voice, voiceState = "idle", voiceLine: line, voiceLineLate: lineLate, voiceBack: back, voiceMic: mic, voiceNothingHeard: nothingHeard } = s.view;
    if (s.calling && !voice) return { state: "listening" as const, line: "connecting" as const, heard: "", said: "" };
    if (!voice) return { state: s.dictateStopping ? ("writing" as const) : ("dictating" as const), heard: "", said: "" };
    const turn = lastTurn(s);
    return { state: voiceState === "idle" ? ("listening" as const) : voiceState, line, lineLate, back, mic, nothingHeard, heard: turn?.q ?? "", said: turn?.a ?? "" };
  }, shallowEqual);
  return <Talk {...talking} levels={sound.levels} onStop={() => void run("line" in talking ? stopVoice() : endDictation())} />;
}

export function Line() {
  const run = useRun();
  const opened = useHover((s) => s.open);
  const line = useHover(selectLine, shallowEqual);
  if (line.id === "voice") return <div id="talk" data-state="voice" onClick={() => opened || run(open(false))}><Talks /><Going /></div>;
  if (opened) return <div id="line" data-state="open"><Field /></div>;
  return <div id="line" className={line.words ? "" : "dim"} data-state={line.id} onClick={() => run(open(true))}><Closed line={line} /></div>;
}
