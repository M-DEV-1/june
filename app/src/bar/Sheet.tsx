/** What stands under the open line: June's answer, or the one thing in front that waits, then what could not be done, the running jobs and the recording. */

import { useEffect, useRef, type ReactNode } from "react";
import { shallowEqual } from "react-redux";

import { cannotReach, IN_WORDS, replyOf } from "../actions";
import type { Box } from "../box";
import { markdown } from "../markdown";
import { isJobLive } from "../shared/job";
import { costLine } from "../next/format";
import { stepLabel } from "../state";
import { AT_WORK, type Stage } from "../step";
import { useHover, useRun, useTall } from "./hooks";
import { Deaf, Going } from "./Line";
import { next } from "./events";
import { askJune, askNext } from "./june";
import { doneTalking, pressNotice } from "./notices";
import { again, answerInWords, answersTo, pauseJob, pressNeed, pressStep, stopCall, stopJob } from "./sending";
import { selectCard, selectPlace } from "./shown";
import { h, lastTurn, NOTICE, type Hover } from "./store";

/** Text as it was written, with nothing in it read as markup but what markdown.ts lets through. */
const Fold = ({ line, children }: { line: string; children: ReactNode }) => <details><summary dir="auto">{line}</summary>{children}</details>;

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
          <p className="ans" role="alert" dir="auto">June could not answer: {turn.a}</p>
          {turn.detail && <Fold line="The whole message"><p dir="auto">{turn.detail}</p></Fold>}
        </>
      ) : turn.a ? (
        <div className="ans" dir="auto" tabIndex={-1} dangerouslySetInnerHTML={{ __html: markdown(turn.a) }} />
      ) : (
        (asking || live) && <p className="doing" dir="auto">{now ? stepLabel(now.name, now.detail) : "Thinking"}</p>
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
  return <textarea ref={field} rows={1} dir="auto" aria-label={label} value={text} onPointerDown={() => run(h.keyed())} onChange={(e) => run(h.drafted({ id, text: e.target.value }))} />;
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

/** Gives the line to the card in front, for an answer in the owner's own words. */
function Words() {
  const run = useRun();
  const card = useHover(selectCard);
  const to = answersTo(card);
  return to && <button type="button" onClick={() => run(answerInWords(to))}>{IN_WORDS}</button>;
}

/** The one thing in front, with what can be pressed on it. While the line is for it, the line is its only answer. */
function Card({ card: { lead, question, step }, id, aimed }: { card: Box; id: string; aimed: boolean }) {
  const run = useRun();
  const { at, of } = useHover(selectPlace, shallowEqual);
  const drafts = useHover((s) => s.drafts);
  const copied = useHover((s) => s.copied === id);
  const notice = useHover((s) => s.view.notice);
  const need = question?.need;
  const draft = drafts[id] ?? question?.draft ?? "";
  const more = at ? of > 1 && `${at} of ${of}` : of > 0 && `+${of}`;
  const [replies, later] = [question?.replies.filter((r) => r.look !== "later") ?? [], question?.replies.filter((r) => r.look === "later") ?? []];
  const button = (r: { key: string; label: string; look: string }) => <button key={r.key} type="button" className={r.look} onClick={() => (need ? run(pressNeed(need, r.key, replyOf(r.key), draft)) : notice && run(pressNotice(notice, r.key)))}>{r.key === "copy" && copied ? "Copied" : r.label}</button>;
  return (
    <section className="card" aria-label={question?.text ?? lead}>
      <h1 dir="auto">{question?.text ?? lead}</h1>
      {need && question.where && !aimed && <small dir="auto">{question.where}</small>}
      {question?.about && <p className="about" dir="auto">{question.about}</p>}
      {!!question?.points?.length && <ul>{question.points.map((p) => <li key={p} dir="auto">{p}</li>)}</ul>}
      {question?.asked && <p className={need?.allow ? "cmd" : "asked"} dir="auto">{question.asked}</p>}
      {question?.rest && <Fold line={question.points ? "Where and how to fix them" : "The rest of what it asked"}><p dir="auto">{question.rest}</p></Fold>}
      {question && !need && question.where && <p className="about" dir="auto">{question.where}</p>}
      {question?.draft && <Draft id={id} text={draft} label={need?.review ? "The note" : "The reply"} />}
      {need?.source === "session" && !need.say && <p className="about">{cannotReach(need)}</p>}
      {step && !aimed && <StepPart item={step.item} stage={step.stage} />}
      {!aimed && question && question.replies.length > 0 && !step && (
        <div className="row">
          {replies.map(button)}
          {need && <Words />}
          {later.map(button)}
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
      <button type="button" className="quiet" aria-label={`Stop ${j.title}`} onClick={() => run(stopJob(j.id))}>Stop</button>
    </div>
  ));
}

/** What the sheet shows, in one piece. */
function useShown() {
  const now = useHover((s) => {
    const talk = s.talking || s.view.voice ? lastTurn(s) : undefined;
    const aimed = !talk && s.to && "need" in s.to ? s.to.need.id : undefined;
    return { notice: s.view.notice, talk, voice: !!s.view.voice, asking: s.view.state === "asking", card: selectCard(s), front: s.front, others: selectPlace(s).of, to: s.to, aimed, trouble: s.trouble, unsent: s.unsent, sending: s.sending, told: s.told, jobs: s.jobs, call: !!s.call, waits: s.next.length };
  }, shallowEqual);
  // Nothing changes between a button going down and coming up, or the press would have nothing to land on.
  const pressing = useHover((s) => s.pressing);
  const kept = useRef(now);
  if (!pressing) kept.current = now;
  return kept.current;
}

export function Sheet() {
  const run = useRun();
  const { notice, talk, voice, asking, card, front, others, to, aimed, trouble, unsent, sending, told, jobs, call, waits } = useShown();
  const keys = useHover((s) => s.keys);
  // A pressed button may go with what it stood on; the line takes the keyboard the bar has, so typed words and Escape still reach it.
  useEffect(() => {
    if (keys && document.activeElement === document.body && getSelection()?.isCollapsed !== false) document.querySelector<HTMLElement>("#line textarea")?.focus();
  });
  const running = talk ? [] : jobs.filter((j) => j.state === "running" && j.title);
  const mine = to && "need" in to ? to.need : undefined;
  // All that is shown and sent counts, so nothing the daemon has changed takes a press meant for what stood here before.
  const on = talk ? [talk.at, asking, talk.failed, talk.job?.id, talk.job?.state, waits] : card && [front, card, front === NOTICE && notice];
  if (voice && talk && !talk.q && !talk.a) return null;
  if (!talk && !card && !trouble && !unsent.length && !sending && !told && !call && running.length === 0) return null;
  return (
    <div id="more" role="dialog" aria-label="June" aria-live="polite">
      {!voice && <Going />}
      <Deaf on={on}>
        {voice && talk ? <><p className="q" dir="auto">{talk.q}</p><div className="ans" dir="auto" dangerouslySetInnerHTML={{ __html: markdown(talk.a) }} /></>
          : talk ? <Answer turn={talk} asking={asking} others={others} />
          : mine && mine.id !== front ? <section className="card"><h1 dir="auto">{mine.line}</h1><p className="asked" dir="auto">{mine.question}</p></section>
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
        {call && !talk && <div className="row"><button type="button" onClick={() => void run(stopCall())}>Stop recording</button></div>}
      </Deaf>
    </div>
  );
}
