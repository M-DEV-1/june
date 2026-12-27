/** The turn list: everything said in one conversation, oldest first, with a heading between one day and the next, the question in flight, and a "do:" job's own turn at the end. */

import { stepLabel } from "../state";
import { Fragment, lazy, Suspense, useDeferredValue } from "react";

import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import type { ConversationView, Turn } from "./api";
import { dayHeading, sourcedTurns, stepDetail, turnText } from "./format";
import {
  Blank,
  HEAD,
  MEASURE,
  Reading,
  Scroller,
  TAIL,
  useOpenSettingsAt,
  useReading,
} from "./parts";
import type { JobRun, Run } from "./store";
import { ReplyMeta } from "./chat-reply";
import { ThreadRail } from "./chat-rail";
import { JobTurn } from "./chat-job";
import { WorkingDots } from "./working-dots";
import { Face } from "./face";

/** The reply renderer, fetched with the first reply shown, since it is over a third of the page's code and only chats use it. */
const ReplyMarkdown = lazy(() => import("./chat-markdown").then((m) => ({ default: m.ReplyMarkdown })));

/** How many of a chat's last turns are drawn first, more than a tall window shows. */
const LAST_TURNS = 12;

/** What the question in flight shows while it runs: the tools called so far as a list of steps down a rule, and under them the dot grid — the one shape that means June is busy, whether nothing has arrived yet or the answer is still streaming in. Input: the run. Output: the block. A tool step already says what it did, so the run's status words are left off when they only repeat the last one. */
function Working({ run }: { run: Run }) {
  const last = run.steps[run.steps.length - 1];
  const line = run.status && run.status !== last?.detail ? run.status : "";
  return (
    <>
      {run.steps.length ? (
        <ol className="flex flex-col gap-1.5 border-l border-hairline-strong pl-4">
          {run.steps.map((s) => (
            <li
              key={s.n}
              className="flex items-center gap-1.5 text-meta text-muted-foreground"
            >
              {/* A face only where one means something: a step the daemon marked failed. A face on every row would be a bullet point wearing a face, which is the thing to avoid. */}
              {s.failed ? <Face state="refused" className="text-micro" /> : null}
              <span className="font-medium text-foreground">{stepLabel(s.name, "")}</span>
              {s.detail ? (
                <span className="ml-2" title={s.detail}>
                  {stepDetail(s.detail, s.name)}
                </span>
              ) : null}
            </li>
          ))}
        </ol>
      ) : null}
      {run.answer ? (
        <div>
          <div className="flex gap-2.5">
            <Face state="thinking" className="text-micro" />
            <p className="whitespace-pre-wrap">{run.answer}</p>
          </div>
          <div className="mt-1.5">
            <WorkingDots />
          </div>
        </div>
      ) : (
        <div className="flex gap-2.5">
          <Face state="thinking" className="text-micro" />
          <div className="flex flex-col gap-1.5">
            {line ? <p className="text-muted-foreground">{line}</p> : null}
            <WorkingDots />
          </div>
        </div>
      )}
    </>
  );
}

/** What the thread shows while the daemon's answer is still on its way: three bars the shape of a short exchange, so the pane has the weight of a conversation rather than blinking from nothing to everything. Input: none. Output: the bars. */
function ThreadSkeleton() {
  return (
    <Scroller bodyClassName={`${HEAD} ${TAIL}`}>
      <div className={`flex flex-col gap-6 ${MEASURE}`} aria-hidden>
        <Skeleton className="ml-auto h-8 w-56 rounded-xl" />
        <div className="flex flex-col gap-2">
          <Skeleton className="h-4 w-full" />
          <Skeleton className="h-4 w-[92%]" />
          <Skeleton className="h-4 w-[64%]" />
        </div>
      </div>
    </Scroller>
  );
}

/** The one line a screen reader hears about a conversation without being read every token as it streams in: the last thing actually said in it, once it has landed — a finished reply, or that the ask failed. It is silent about the run in flight, which is `run.answer` growing piece by piece, because announcing each piece would drown out everything else on the page; the region only moves once the streamed answer has settled into the conversation's own turns. Input: the turns loaded so far. Output: the sentence to announce, or "" when nothing has been said yet. */
function lastReplyAnnouncement(turns: Turn[]): string {
  const last = [...turns].reverse().find((t) => t.role !== "you" && t.kind !== "shown");
  if (!last) return "";
  return last.kind === "error" ? "Could not answer that." : turnText(last);
}

/** What the user said, as it sits in the thread. Input: the words. Output: the bubble. Your own message is the only surface in the thread; June's reply is prose on the page. The surface is a neutral one, because the accent is kept for the focus ring and the one action. */
function Said({ text }: { text: string }) {
  return <div className="max-w-[85%] self-end rounded-xl bg-secondary px-3.5 py-2.5 whitespace-pre-wrap">{text}</div>;
}

/** The rule between one day's turns and the next, with the day's name in the middle of it. Input: the heading. Output: the line. */
function DayLine({ heading }: { heading: string }) {
  return (
    <div className="flex items-center gap-3 pt-2 text-meta text-muted-foreground">
      <span className="h-px flex-1 bg-border" />
      {heading}
      <span className="h-px flex-1 bg-border" />
    </div>
  );
}

/** Whether a failed answer is one Settings → Brain fixes: no key, a refused key, an expired login, no brain at all, or a spent allowance another brain could cover. Input: the sentence the turn shows. Output: the answer. */
function brainTrouble(text: string): boolean {
  return /\b(key|brain|sign in|login|allowance)\b/i.test(text);
}

/** One turn as it reads in the thread: the user's own words in a bubble, or June's reply as prose with the grey line under it. Input: the turn, and whether what the reply read is folded under it rather than shown in the rail beside the thread. Output: the turn. */
function ThreadTurn({ turn, folded }: { turn: Turn; folded: boolean }) {
  const openSettingsAt = useOpenSettingsAt();
  if (turn.role === "you") return <Said text={turn.text} />;
  // What the bar showed when the words were typed is for June to read. It is often about something else, so the thread does not show it.
  if (turn.kind === "shown") return null;
  return (
    <div id={`turn-${turn.id}`} className={turn.kind === "error" ? "border-l-2 border-destructive/40 pl-4" : ""}>
      {/* Only a reply that went wrong opens with a face. An ordinary answer does not need one announcing it — the words are the reply, and a face on every turn is decoration. */}
      {turn.kind === "error" ? (
        <div className="mb-1">
          <Face state="refused" />
        </div>
      ) : null}
      <Suspense fallback={<p className="whitespace-pre-wrap">{turnText(turn)}</p>}>
        <ReplyMarkdown text={turnText(turn)} />
      </Suspense>
      {/* A failure the person can fix carries the way to fix it, so the sentence never has to send anyone to a terminal or a file. */}
      {turn.kind === "error" && brainTrouble(turnText(turn)) ? (
        <Button variant="outline" size="sm" className="mt-2" onClick={() => openSettingsAt("brain")}>
          Open Brain settings
        </Button>
      ) : null}
      <ReplyMeta turn={turn} folded={folded} />
    </div>
  );
}

/** The question in flight, above what it has produced so far. Input: the run and the turns already in the thread. Output: the asked bubble and the working block. The daemon writes the question into the conversation as soon as the ask starts, so anything that reads the conversation again while the answer is still streaming brings that question back as a turn — and the thread then drew it twice, once as a stored turn and once as the run's own bubble. The run's bubble is the one that gives way. */
function RunTurn({ run, turns }: { run: Run; turns: Turn[] }) {
  const last = turns[turns.length - 1];
  const doubled = last?.role === "you" && last.text.trim() === run.question.trim();
  return (
    <>
      {doubled ? null : <Said text={run.question} />}
      <Working run={run} />
    </>
  );
}

/** A "do:" job as it sits in the thread: what it was asked to do, and under it what it is doing. Input: the job. Output: the two blocks. */
function JobBlock({ job }: { job: JobRun }) {
  return (
    <>
      <Said text={job.goal} />
      <JobTurn job={job} />
    </>
  );
}

/** The one line a screen reader hears about a conversation, read out loud once a reply has actually landed and nowhere near the run in flight above — that one is streaming text a word at a time, which is not something a screen reader should be made to read piecemeal. Input: the turns loaded so far. Output: the live region. */
function Announce({ turns }: { turns: Turn[] }) {
  return (
    <div aria-live="polite" aria-atomic="true" aria-label="The latest reply" className="sr-only">
      {lastReplyAnnouncement(turns)}
    </div>
  );
}

/** Which reply the rail is about. In a wide pane what a reply read sits beside the thread rather than folded under it, for whichever reply is being read now. Only replies that read something or called something are worth following, so only those are watched — and the page asks sourcedTurns the same question to tell the composer how wide to be. Input: the turns, and whether this thread puts sources in a rail at all. Output: the reply being read, or the last one that has sources when the scroll has not reached any of them. */
function useShowing(turns: Turn[], railed: boolean): Turn | undefined {
  const answered = sourcedTurns(turns);
  const { active } = useReading(railed ? answered.map((t) => `turn-${t.id}`) : []);
  return answered.find((t) => `turn-${t.id}` === active) ?? answered[answered.length - 1];
}

/** The turns themselves, oldest first, with a rule between one day and the next. Input: the turns, the moment the day headings are read against, and whether what a reply read is folded under it. Output: the turns. */
function Turns({ turns, now, folded }: { turns: Turn[]; now: Date; folded: boolean }) {
  let lastDay = "";
  return (
    <>
      {turns.map((t) => {
        const heading = dayHeading(t.when, now);
        const first = heading && heading !== lastDay;
        if (first) lastDay = heading;
        return (
          <Fragment key={t.id}>
            {first ? <DayLine heading={heading} /> : null}
            <ThreadTurn turn={t} folded={folded} />
          </Fragment>
        );
      })}
    </>
  );
}

/** Everything said in one conversation, oldest first, with a heading between one day and the next and the question in flight at the end. Input: the conversation, whether the daemon answered, whether it has not answered yet, the line to show when it holds nothing, the sentence under that line, the action to offer beside it, and the run in flight when it belongs to this conversation. Output: the scrolling thread, set at the window's one reading measure. */
export function Thread({
  view,
  up,
  loading,
  empty,
  hint,
  action,
  run,
  job,
  wide = false,
  sources = true,
  newest,
}: {
  view?: ConversationView;
  up: boolean;
  loading?: boolean;
  empty: string;
  hint?: string;
  action?: React.ReactNode;
  run?: Run;
  /** A "do:" job asked from this conversation, shown as the turn after it. */
  job?: JobRun;
  wide?: boolean;
  /** Whether a wide pane puts what a reply read in a rail beside the thread. True on Chats, where the thread is the page; false on Tasks, where the thread is the lower half of a split and the page is meant to stay one column. */
  sources?: boolean;
  /** Which conversation this is. Opening a different one shows its newest turn rather than the top of it. */
  newest?: string;
}) {
  const now = new Date();
  // A chat opens at its end, so its last turns are drawn at once and the ones above them right after.
  const all = view?.turns ?? [];
  const turns = useDeferredValue(view?.id, "") === view?.id ? all : all.slice(-LAST_TURNS);
  const showing = useShowing(turns, wide && sources);
  // Nothing to draw at all: no turns, no question in flight and no job. The line and the skeleton both hang off this one question.
  const nothing = !turns.length && !run && !job;

  const announce = <Announce turns={turns} />;

  if (nothing && loading)
    return (
      <>
        {announce}
        <ThreadSkeleton />
      </>
    );

  if (nothing) {
    return (
      <>
        {announce}
        <Scroller bodyClassName="flex">
          <Reading wide={wide} rail={wide ? <div aria-hidden /> : undefined}>
            <div className="flex h-full">
              <Blank up={up} empty={empty} hint={hint} action={action} />
            </div>
          </Reading>
        </Scroller>
      </>
    );
  }

  // In a narrow pane there is no track to reserve at all; in a wide one ThreadRail decides what fills it.
  const rail = wide ? <ThreadRail sources={sources} job={job} showing={showing} /> : undefined;

  return (
    // A thread starts at the top of the pane under the header and grows downwards, the way every other chat window works. A short one leaves the empty space below it rather than floating in the middle of a tall pane, and a long one simply scrolls, with the newest turn last.
    <>
      {announce}
      <Scroller
        newest={newest}
        bodyClassName={`flex flex-col justify-start gap-6 ${HEAD} ${TAIL}`}
      >
        <Reading wide={wide} rail={rail}>
          <div className="flex flex-col gap-6">
            <Turns turns={turns} now={now} folded={!wide || !sources} />
            {run ? <RunTurn run={run} turns={turns} /> : null}
            {job ? <JobBlock job={job} /> : null}
          </div>
        </Reading>
      </Scroller>
    </>
  );
}
