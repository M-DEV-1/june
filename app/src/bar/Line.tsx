/** June's pill while the bar is closed, dots at the left with words beside them only where there is something to say, and the line to type on while it is open. */

import { useEffect, useRef, useState, type ReactNode } from "react";
import { shallowEqual } from "react-redux";

import { DEAF_MS } from "../box";
import { YOUR_REPLY } from "../actions";
import { TELL } from "../step";
import { useHover, useRun, useTall } from "./hooks";
import { continueInJune, open, setUpTalking, takeKeys } from "./june";
import { again, goBack, letGo, stopCall, stopJob, submit, type, undo } from "./sending";
import { selectLine, selectPlace, selectWaits, type Line as Says } from "./shown";
import { Dots } from "./Dots";
import { answered, h, lastTurn } from "./store";
import { endDictation, stopVoice, toggleVoice } from "./talking";
import { Frame, Stop, Talk } from "./talk";

/** A running time as minutes and seconds. */
export function elapsed(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}
export function Clock({ since }: { since: number }) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  return <span className="clock">{elapsed(now - since)}</span>;
}

/** How long the pill that has grown by itself takes no press, in milliseconds, since the owner may have been about to press what is under it: the 360 until its words stand (see `show` in styles.css), and 500 to see them. */
const GREW_DEAF_MS = 360 + 500;
/** Lets no press through for a moment after what stood here has changed. Input: everything a press here acts on, as the owner sees it, or nothing while there is nothing to press, and whether it has come up by itself. */
export function Deaf({ on, uncalled = false, children }: { on: unknown; uncalled?: boolean; children: ReactNode }) {
  const id = on ? JSON.stringify(on) : "";
  // `gone` is when something last stood here, since what comes right after it takes its place too.
  const now = useRef({ id, until: uncalled ? Date.now() + GREW_DEAF_MS : 0, gone: 0 });
  if (now.current.id !== id) {
    const { id: was, gone } = now.current;
    now.current = { id, until: was || Date.now() - gone < DEAF_MS ? Date.now() + DEAF_MS : 0, gone: was ? Date.now() : gone };
  }
  return <div onClickCapture={(e) => Date.now() < now.current.until && (e.preventDefault(), e.stopPropagation())}>{children}</div>;
}

/** The way to take back what waits to go. */
export function Held() {
  const run = useRun();
  return (
    <button
      type="button"
      className="side"
      // It is taken back from the moment it is pressed down, however long the button is held.
      onPointerDown={(e) => e.button === 0 && run(h.grasped())}
      onKeyDown={(e) => e.key === " " && run(h.grasped())}
      onBlur={() => run(letGo())}
      onClick={(e) => (e.stopPropagation(), run(undo()))}
    >
      Undo
    </button>
  );
}

/** What waits to go, on a row of its own where the line is taken. */
export function Going() {
  const sending = useHover((s) => s.sending);
  return sending && <p className="told"><Dots key={sending.at} px="count" since={sending.at} /><span dir="auto">{sending.says}</span><Held /></p>;
}

function Closed({ line }: { line: Says }) {
  const run = useRun();
  const call = useHover((s) => s.call);
  const job = useHover((s) => lastTurn(s)?.job);
  const back = useHover((s) => s.back);
  const trouble = useHover((s) => s.trouble ?? s.unsent[s.unsent.length - 1]);
  const sending = useHover((s) => s.sending?.at);
  const jobs = useHover((s) => s.jobs);
  const waits = useHover(selectWaits);
  const [came, setCame] = useState<{ x: number; at: number }>();
  // The page is not always told that the pointer has left, and then only the store knows.
  const over = useHover((s) => s.over);
  const { id, px, words, second } = line;
  const press = (label: string, does: () => unknown, name = label) => <button type="button" className="side" aria-label={name} onClick={(e) => (e.stopPropagation(), does())}>{label}</button>;
  const stops = (id === "acting" || id === "thinking") && job;
  const wayBack = back && id !== "sending";
  if (id === "record" && call)
    return (
      <div className="pill frame">
        <button type="button" className="june" aria-label={`Open June. ${line.says}`}>
          <Frame dots={<Dots px={px} />}>
            <span className="says" data-call><span dir="auto">{words}</span><Clock since={call.startedAt} /></span>
          </Frame>
        </button>
        <span className="sr" role="status">{line.says}</span>
        <Deaf on={wayBack && [back]}>{wayBack && press("Back", () => run(goBack()), "Back to the window before")}</Deaf>
        <Deaf on={[id]}><Stop label="Stop recording" onStop={() => void run(stopCall())} /></Deaf>
      </div>
    );
  return (
    <div className="pill" data-bare={!words && !wayBack} onPointerEnter={(e) => setCame({ x: e.clientX, at: Date.now() })} onPointerLeave={() => setCame(undefined)}>
      <button type="button" className="june" aria-label={line.says ? `Open June. ${line.says}` : "Open June"}>
        <Dots key={sending} px={px} since={sending} jobs={jobs} waits={waits} came={over ? came : undefined} />
        {words && <span key={id} className="words" dir="auto"><b>{words}</b>{second && <span>{second}</span>}</span>}
      </button>
      <span className="sr" role="status">{line.says}</span>
      <Deaf on={(sending && [sending]) || (stops && [stops.id]) || (id === "trouble" && [trouble]) || (wayBack && [back])}>
        {sending && <Held />}
        {stops && <Stop label="Stop what June is doing" onStop={() => void run(stopJob(stops.id))} />}
        {id === "trouble" && trouble?.again && press("Try again", () => run(again(trouble)))}
        {wayBack && press("Back", () => run(goBack()), "Back to the window before")}
      </Deaf>
    </div>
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
      <Dots px={asking ? "ponder" : failed || down ? "fail" : waits ? "ask" : "open"} />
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
  const beside = useHover((s) => ({ recording: !!s.call, waits: selectPlace(s).of > 0 || !!s.trouble || s.unsent.length > 0 }), shallowEqual);
  const talking = useHover((s) => {
    const { voice, voiceState = "idle", voiceLine: line, voiceLineLate: lineLate, voiceBack: back, voiceMic: mic, voiceNothingHeard: nothingHeard, voiceHearing: hearing } = s.view;
    if (s.calling && !voice) return { state: "listening" as const, line: "connecting" as const, heard: "", said: "" };
    if (!voice) return { state: s.dictateStopping ? ("writing" as const) : ("dictating" as const), heard: "", said: "" };
    const turn = lastTurn(s);
    // Words still being spoken join a sentence June has not answered, just as the final "heard" will.
    const words = hearing ? `${turn && !turn.a ? turn.q : ""} ${hearing}`.trim() : "";
    return { state: voiceState === "idle" ? ("listening" as const) : voiceState, line, lineLate, back, mic, nothingHeard, hearing: words, heard: turn?.q ?? "", said: turn?.a ?? "" };
  }, shallowEqual);
  return <Talk {...talking} {...beside} onStop={() => void run("line" in talking ? stopVoice() : endDictation())} />;
}

export function Line() {
  const run = useRun();
  const opened = useHover((s) => s.open);
  const line = useHover(selectLine, shallowEqual);
  if (line.id === "voice") return <div id="talk" data-state="voice"><Talks /><Going /></div>;
  if (opened) return <div id="line" data-state="open"><Field /></div>;
  return <div id="line" data-state={line.id} onClick={() => run(open(true))}><Closed line={line} /></div>;
}
