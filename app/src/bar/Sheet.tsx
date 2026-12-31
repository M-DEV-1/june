/** What stands under the open line: June's answer, or the one thing in front that waits, then what could not be done, the running jobs and the recording. */

import { useEffect, useRef, type ReactNode } from "react";
import { shallowEqual } from "react-redux";

import { cannotReach, IN_WORDS, replyOf } from "../actions";
import type { Box, Reply } from "../box";
import { markdown } from "../markdown";
import { face, type JuneState } from "../shared/faces";
import { isJobLive } from "../shared/job";
import { costLine } from "../next/format";
import { stepLabel } from "../state";
import { AT_WORK, type Stage } from "../step";
import { Stop } from "./talk";
import { Dots } from "./Dots";
import { useHover, useRun, useTall } from "./hooks";
import { Clock, Deaf, Going } from "./Line";
import { next } from "./events";
import { askJune, askNext, open, takeKeys } from "./june";
import { doneTalking, pressNotice } from "./notices";
import { again, answerInWords, answersTo, pauseJob, pressNeed, pressStep, stopCall, stopJob } from "./sending";
import { selectCard, selectPlace, stillWaits } from "./shown";
import { h, lastTurn, NOTICE, type Asked, type Hover } from "./store";

/** Text as it was written, with nothing in it read as markup but what markdown.ts lets through. */
const Fold = ({ line, open, children }: { line: string; open?: boolean; children: ReactNode }) => <details open={open}><summary dir="auto">{line}</summary>{children}</details>;

/** June's face, where she speaks to the owner. */
const Face = ({ state }: { state: JuneState }) => <span className="face" aria-hidden="true">{face(state)}</span>;

type Turn = NonNullable<ReturnType<typeof lastTurn>>;

/** The owner's question, then what June is doing or her answer, and the questions that wait for it. A failed question is one sentence with a way to ask it again. */
function Answer({ turn, asking, others }: { turn: Turn; asking: boolean; others: number }) {
  const run = useRun();
  const earlier = useHover((s) => s.view.matters[s.view.current].turns.slice(-s.shown, -1), shallowEqual);
  const waiting = useHover((s) => s.next);
  const steps = (turn.steps ?? []).filter((s) => !s.error);
  const now = steps[steps.length - 1];
  const live = turn.job && isJobLive(turn.job.state) ? turn.job : undefined;
  const sources = turn.evidence ?? [];
  return (
    <>
      {earlier.map((t) => (
        <div key={t.at} className="earlier">
          <p className="q" dir="auto">{t.q}</p>
          {t.a && !t.failed ? <div className="ans" dir="auto" dangerouslySetInnerHTML={{ __html: markdown(t.a) }} /> : <p className="ans" dir="auto">{t.a ? `June could not answer: ${t.a}` : "The next question was asked before June answered."}</p>}
        </div>
      ))}
      <p className="q" dir="auto">{turn.q}</p>
      {turn.failed ? (
        <>
          <div className="hers"><Face state="refused" /><p className="ans" role="alert" dir="auto">June could not answer: {turn.a}</p></div>
          {turn.detail && <Fold line="The whole message"><p dir="auto">{turn.detail}</p></Fold>}
        </>
      ) : turn.a ? (
        <div className="hers"><Face state="speaking" /><div className="ans" dir="auto" tabIndex={-1} dangerouslySetInnerHTML={{ __html: markdown(turn.a) }} /></div>
      ) : (
        (asking || live) && <div className="hers"><Face state="thinking" /><p className="doing" dir="auto">{now ? stepLabel(now.name, now.detail) : "Thinking"}</p></div>
      )}
      {live?.question && <p className="ans" dir="auto">{live.question}</p>}
      {turn.a && steps.length > 0 && <Fold line="What June did">{steps.map((s, i) => <p key={i} dir="auto">{stepLabel(s.name, s.detail)}</p>)}</Fold>}
      {sources.length > 0 && <Fold line={`From ${[...new Set(sources.map((s) => s.title))].join(", ")}`}>{sources.map((s, i) => <div key={i}><b>{s.title}</b> <span className="mute">{s.meta}</span><div dangerouslySetInnerHTML={{ __html: markdown(s.body) }} /></div>)}</Fold>}
      <div className="row">
        {turn.failed && <button type="button" className="yes" onClick={() => run(askJune(turn.q))}>Try again</button>}
        {live && <button type="button" onClick={() => run(stopJob(live.id))}>Stop</button>}
        {live && <button type="button" onClick={() => run(pauseJob(live.id, live.state !== "paused"))}>{live.state === "paused" ? "Resume" : "Pause"}</button>}
        {!asking && !live && <button type="button" className="later" onClick={() => run(doneTalking())}>{others ? `Done · ${others} waiting` : "Done"}</button>}
        {turn.job?.spend && <small>{costLine(turn.job.spend)}</small>}
      </div>
      {waiting.map((w, i) => <p key={i} className="q" dir="auto">{i ? "Then" : "Next"}: {w.text}</p>)}
      {waiting.length > 0 && <div className="row"><button type="button" onClick={() => run(askNext())}>Ask it now</button></div>}
    </>
  );
}

/** A reply or a note the owner can change before it goes, as tall as its text up to six lines. */
function Draft({ id, text, label }: { id: string; text: string; label: string }) {
  const run = useRun();
  const field = useTall(text);
  return <textarea ref={field} rows={1} dir="auto" aria-label={label} value={text} onPointerDown={() => void run(takeKeys())} onChange={(e) => run(h.drafted({ id, text: e.target.value }))} />;
}

/** A step June can take: its button, her words while it runs, then what it made, or why it could not be done. */
function StepPart({ item, stage }: { item: string; stage: Stage }) {
  const run = useRun();
  const copied = useHover((s) => s.copied === item);
  const press = (act: string, label: string, look = "") => <button type="button" className={look} onClick={() => void run(pressStep(act, item, stage))}>{label}</button>;
  if (stage.at === "running") return <p className="doing" role="status">{stage.label || AT_WORK}</p>;
  return (
    <>
      {stage.at === "ready" && stage.ready.note && <p className="about" dir="auto">{stage.ready.note}</p>}
      {stage.at === "ready" && stage.ready.text && <p className="made" dir="auto">{stage.ready.text}</p>}
      {stage.at === "failed" && <p className="about" role="alert" dir="auto">{stage.says}</p>}
      {stage.at === "offer" && stage.goal && <p className="about" dir="auto">{stage.goal}</p>}
      <div className="row">
        {stage.at === "offer" && press("go", stage.label, "yes")}
        {stage.at === "failed" && press("go", "Try again", "yes")}
        {stage.at === "ready" && stage.ready.text && press("copy", copied ? "Copied" : "Copy", "yes")}
        {stage.at === "ready" && stage.ready.text && press("done", "Done")}
        <Words />
        {press("later", "Not now", "later")}
      </div>
    </>
  );
}

/** Gives the line to a card, the one in front where none is given, for an answer in the owner's own words. */
function Words({ of }: { of?: Box }) {
  const run = useRun();
  const front = useHover(selectCard);
  const card = of ?? front;
  const to = answersTo(card);
  return to && <button type="button" onClick={(e) => (e.stopPropagation(), run(answerInWords(to)))}>{IN_WORDS}</button>;
}

/** What can be pressed on a card. Input: the thing it is about, its question, and the text that goes when Send is pressed. */
function Replies({ id, question, notice, draft = "", replies }: { id: string; question: NonNullable<Box["question"]>; notice?: Hover["view"]["notice"]; draft?: string; replies: Reply[] }) {
  const run = useRun();
  const copied = useHover((s) => s.copied === id);
  return replies.map((r) => (
    <button key={r.key} type="button" className={r.look} onClick={(e) => (e.stopPropagation(), question.need ? run(pressNeed(question.need, r.key, replyOf(r.key), draft)) : notice && run(pressNotice(notice, r.key)))}>{r.key === "copy" && copied ? "Copied" : r.label}</button>
  ));
}

/** What the pill asks when it has grown by itself: one thing, what a press on it would send or run, and the buttons that do it. A press beside them opens the bar on it. */
export function Asks({ asked: { id, card, notice } }: { asked: Asked }) {
  const run = useRun();
  const { lead, question, step } = card;
  const need = question?.need;
  // Going somewhere else is not offered here.
  const replies = question?.replies.filter((r) => !["open", "default", "link"].includes(r.key)) ?? [];
  // With no answer ready to press, the owner's own words are the answer, and then the question stands in full. Why a job failed stands there too.
  const words = card.answers && !replies.some((r) => r.look !== "later");
  const seen = need?.allow || words || (need && step) ? question?.asked : (question?.draft ?? (need ? "" : question?.where));
  return (
    <Deaf on={[id]} uncalled>
      <div id="line" className="pill asks" data-state="asks" onClick={() => run(open(false))}>
        <Dots px="ask" />
        <section aria-live="polite" aria-label={question?.text ?? lead}>
          <h1 dir="auto">{question?.text ?? lead}</h1>
          {seen && <p className={need?.allow ? "cmd" : "about"} dir="auto">{seen}</p>}
          {step ? <div onClick={(e) => e.stopPropagation()}><StepPart item={step.item} stage={step.stage} /></div> : question && <div className="row">{words && <Words of={card} />}<Replies id={id} question={question} notice={notice} draft={question.draft} replies={replies} /></div>}
        </section>
      </div>
    </Deaf>
  );
}

/** The one thing in front, with what can be pressed on it. While the line is for it, the line is its only answer. */
function Card({ card: { lead, question, step }, id, aimed }: { card: Box; id: string; aimed: boolean }) {
  const run = useRun();
  const { at, of } = useHover(selectPlace, shallowEqual);
  const drafts = useHover((s) => s.drafts);
  const notice = useHover((s) => s.view.notice);
  const need = question?.need;
  const recent = useHover((s) => (s.recent?.id === id ? s.recent : undefined));
  const draft = drafts[id] ?? question?.draft ?? "";
  const more = at ? of > 1 && `${at} of ${of}` : of > 0 && `+${of}`;
  const [replies, later] = [question?.replies.filter((r) => r.look !== "later") ?? [], question?.replies.filter((r) => r.look === "later") ?? []];
  const button = (list: Reply[]) => question && <Replies id={id} question={question} notice={notice} draft={draft} replies={list} />;
  return (
    <section className="card" aria-label={question?.text ?? lead}>
      <div className="hers"><Face state="noticed" /><h1 dir="auto">{question?.text ?? lead}</h1></div>
      {need && question.where && !aimed && <small dir="auto">{question.where}</small>}
      {question?.asked && <p className={need?.allow ? "cmd" : "asked"} dir="auto">{question.asked}</p>}
      {question?.about && <p className="about" dir="auto">{question.about}</p>}
      {!!question?.points?.length && <ul>{question.points.map((p) => <li key={p} dir="auto">{p}</li>)}</ul>}
      {question?.rest && <Fold line={question.points ? "Where and how to fix them" : "The rest of what it asked"}><p dir="auto">{question.rest}</p></Fold>}
      {need?.message && <Fold key={id} line="The whole message" open={need.answered || !question?.about}><div className="made" dir="auto">{need.message}</div></Fold>}
      {question && !need && question.where && <p className="about" dir="auto">{question.where}</p>}
      {question?.draft && <Draft id={id} text={draft} label={need?.review ? "The note" : "The reply"} />}
      {need?.source === "session" && !need.say && <p className="about">{cannotReach(need)}</p>}
      {recent && <p className="about" role="status" dir="auto">{recent.says}</p>}
      {recent?.turns && !need?.message && <div className="made" dir="auto" ref={(el) => void (el && (el.scrollTop = el.scrollHeight))}>{recent.turns}</div>}
      {step && !aimed && <StepPart item={step.item} stage={step.stage} />}
      {!aimed && question && question.replies.length > 0 && !step && (
        <div className="row">
          {button(replies)}
          {need && <Words />}
          {button(later)}
        </div>
      )}
      {more && !aimed && <button type="button" className="quiet next" aria-label={`${more}. Show the next one`} onClick={() => run(next())}>{more}</button>}
    </section>
  );
}

/** The running jobs by name, each with what it does now and its own Stop. They stand under what is in front, so one that ends moves no button above it. */
function Jobs({ jobs }: { jobs: Hover["jobs"] }) {
  const run = useRun();
  return jobs.map((j) => (
    <div key={j.id} className="job">
      <p dir="auto">{j.title}{j.doing && <small dir="auto">{j.doing}</small>}</p>
      <Stop label={`Stop ${j.title}`} onStop={() => void run(stopJob(j.id))} />
    </div>
  ));
}

/** What the sheet shows, in one piece. */
function useShown() {
  const now = useHover((s) => {
    const talk = s.talking ? lastTurn(s) : undefined;
    const aimed = !talk && s.to && "need" in s.to && stillWaits(s, s.to.need) ? s.to.need.id : undefined;
    return { notice: s.view.notice, talk, asking: s.view.state === "asking", card: selectCard(s), front: s.front, others: selectPlace(s).of, to: s.to, aimed, trouble: s.trouble, unsent: s.unsent, sending: s.sending, told: s.told, jobs: s.jobs, call: s.call, waits: s.next.length };
  }, shallowEqual);
  // Nothing changes between a button going down and coming up, or the press would have nothing to land on.
  const pressing = useHover((s) => s.pressing);
  const kept = useRef(now);
  if (!pressing) kept.current = now;
  return kept.current;
}

export function Sheet() {
  const run = useRun();
  const { notice, talk, asking, card, front, others, to, aimed, trouble, unsent, sending, told, jobs, call, waits } = useShown();
  const keys = useHover((s) => s.keys);
  // A pressed button may go with what it stood on; the line takes the keyboard the bar has, so typed words and Escape still reach it.
  useEffect(() => {
    if (keys && document.activeElement === document.body && getSelection()?.isCollapsed !== false) document.querySelector<HTMLElement>("#line textarea")?.focus();
  });
  const running = talk ? [] : jobs.filter((j) => j.state === "running" && j.title);
  const mine = to && "need" in to ? to.need : undefined;
  // All that is shown and sent counts, so nothing the daemon has changed takes a press meant for what stood here before.
  const on = talk ? [talk.at, asking, talk.failed, talk.job?.id, talk.job?.state, waits] : card && [front, card, front === NOTICE && notice];
  if (!talk && !card && !trouble && !unsent.length && !sending && !told && !call && running.length === 0) return null;
  return (
    <div id="more" role="dialog" aria-label="June" aria-live="polite">
      <Going />
      <Deaf on={on}>
        {talk ? <Answer turn={talk} asking={asking} others={others} />
          : mine && mine.id !== front ? <section className="card"><div className="hers"><Face state="noticed" /><h1 dir="auto">{mine.line}</h1></div><p className="asked" dir="auto">{mine.question}</p></section>
          : card && front && <Card key={[front, card.question?.need?.question, card.step?.stage.at].join()} card={card} id={front} aimed={aimed === front || (!!to && "step" in to && to.step.item === front)} />}
      </Deaf>
      <Deaf on={[on, trouble, unsent, running.map((j) => j.id)]}>
        {(trouble || unsent.length > 0) && (
          <div className="unsent">
            {[...(trouble ? [{ id: "", text: "", ...trouble }] : []), ...unsent].map((t) => (
              <div key={t.id} className="trouble" role="alert">
                <p dir="auto">{t.says}</p>
                {t.text && <p className="mute" dir="auto">{t.text}</p>}
                {(t.again || t.id) && (
                  <div className="row">
                    {t.again && <button type="button" onClick={() => run(again(t))}>Try again</button>}
                    {t.id && <button type="button" className="later" onClick={() => run(h.putAway(t.id))}>Put away</button>}
                  </div>
                )}
              </div>
            ))}
          </div>
        )}
        {told && <p className="told" role="status">{told}</p>}
        <Jobs jobs={running} />
        {call && !talk && <div className="row"><span dir="auto">{call.name || "Recording"}</span><Clock since={call.startedAt} /><Stop label="Stop recording" onStop={() => void run(stopCall())} /></div>}
      </Deaf>
    </div>
  );
}
