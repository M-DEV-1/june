/** June's one line at the top of the screen: her face and what is going on while it is closed, the line to type on while it is open, and the talk while she listens. */

import { useCallback, useEffect, useRef, useState } from "react";
import { shallowEqual, useStore } from "react-redux";

import { face, type JuneState } from "../shared/faces";
import { TELL } from "../step";
import { still, useHover, useRun } from "./hooks";
import { again, answered, continueInJune, endDictation, goBack, h, lastTurn, levelNow, open, selectCard, selectLine, setUpTalking, stopCall, stopJob, stopVoice, submit, takeKeys, toggleVoice, type, undo, type Hover, type Line as Says } from "./store";
import { Talk, type Hears } from "./Talk";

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

/** What waits to go, with the way to take it back and one dot for each second left. */
export function Held() {
  const run = useRun();
  return (
    <>
      <span className="count" aria-hidden="true"><i /><i /><i /></span>
      <button type="button" className="well" onClick={(e) => (e.stopPropagation(), run(undo()))}>Undo</button>
    </>
  );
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
  const tryable = useHover((s) => s.trouble?.again);
  const { id, words } = line;
  const press = (label: string, look: string, does: () => unknown, name = label) => <button type="button" className={look} aria-label={name} onClick={(e) => (e.stopPropagation(), does())}>{label}</button>;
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
      {id === "sending" && <Held />}
      {id === "record" && call && <Clock since={call.startedAt} />}
      {id === "record" && press("Stop", "quiet", () => run(stopCall()), "Stop recording")}
      {(id === "acting" || id === "thinking") && job && press("Stop", "quiet", () => run(stopJob(job.id)), "Stop what June is doing")}
      {id === "trouble" && tryable && press("Try again", "well", () => run(again()))}
      {back && id !== "sending" && press("Back", "well", () => run(goBack()), "Back to the window before")}
    </>
  );
}

/** The line to type on. What is typed goes to June unless the line names somebody else. */
function Field() {
  const run = useRun();
  const box = useRef<HTMLInputElement>(null);
  const { input, hint, asking, talking, read, failed, question, keys, down, canTalk, thread, waits } = useHover((s) => {
    const turn = lastTurn(s);
    return { input: s.view.input, hint: s.view.hint, asking: s.view.state === "asking", talking: s.talking, read: answered(s), failed: s.talking && turn?.failed, question: s.talking && !!turn?.job?.question, keys: s.keys, down: s.up === false, canTalk: s.canTalk, thread: s.view.conversationId, waits: !!selectCard(s) };
  }, shallowEqual);
  const to = useHover((s) => s.to);
  useEffect(() => {
    if (keys) box.current?.focus();
  }, [keys]);
  const name = to?.name ?? "June";
  const says = hint || (down ? "June stopped." : question ? "Your answer" : to ? ("step" in to ? TELL : "Your reply, or Esc for June") : asking ? "Ask something else" : talking ? "Ask a follow-up" : "Ask or tell June");
  // The place at the end of the line says who gets the words, and what else can be done while there are none.
  const end: [string, () => unknown] | undefined = down ? undefined : input || to ? [`Enter sends to ${name}`, () => run(submit())] : asking ? undefined : read && !failed && thread ? ["Continue in June", () => run(continueInJune())] : canTalk === false ? ["Set up talking", () => run(setUpTalking())] : ["Shift+Space to talk", () => run(toggleVoice())];
  return (
    <>
      <Face state={down ? "asleep" : asking ? "thinking" : failed || hint ? "refused" : read ? "speaking" : waits ? "noticed" : "watching"} />
      {to && <span className="to" dir="auto">To {to.name}:</span>}
      <input
        ref={box}
        dir="auto"
        autoComplete="off"
        aria-label={`To ${name}`}
        placeholder={says}
        value={input}
        onPointerDown={() => void run(takeKeys())}
        onChange={(e) => run(type(e.target.value))}
        onKeyDown={(e) => {
          if (e.nativeEvent.isComposing) return;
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
  const store = useStore<Hover>();
  const talking = useHover((s) => {
    const turn = s.view.voice ? lastTurn(s) : undefined;
    const { voiceState = "listening", voiceLine: line, voiceLineLate: lineLate, voiceBack: back, voiceMic: mic, voiceNothingHeard: nothingHeard } = s.view;
    return s.view.voice ? { state: voiceState, line, lineLate, back, mic, nothingHeard, heard: turn?.q ?? "", said: turn?.a ?? "" } : { state: "listening" as const, heard: "", said: "" };
  }, shallowEqual);
  // Twenty readings a second go past React, straight to the picture.
  const levels = useCallback((hear: Hears) => {
    let last = levelNow(store.getState());
    if (last) hear(last);
    return store.subscribe(() => {
      const now = levelNow(store.getState());
      if (now && now !== last) hear((last = now));
    });
  }, [store]);
  return <Talk {...talking} levels={levels} onStop={() => void run(store.getState().view.voice ? stopVoice() : endDictation())} />;
}

export function Line() {
  const run = useRun();
  const opened = useHover((s) => s.open);
  const line = useHover(selectLine, shallowEqual);
  if (line.id === "voice") return <div id="line" className="talk" data-state="voice" onClick={() => opened || run(open(false))}><Talks /></div>;
  if (opened) return <div id="line" data-state="open"><Field /></div>;
  return <div id="line" className={line.words ? "" : "dim"} data-state={line.id} onClick={() => run(open(true))}><Closed line={line} /></div>;
}
