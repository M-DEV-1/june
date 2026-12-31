/** The turn list: everything said in one conversation, oldest first, with a heading between one day and the next, the question in flight, and a "do:" job's own turn at the end. */

import { stepLabel } from "../state";
import { Fragment, lazy, Suspense, useDeferredValue } from "react";

import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import type { ConversationView, Turn } from "./api";
import { dayHeading, stepDetail, turnText } from "./format";
import {
  Blank,
  Scroller,
  useOpenSettingsAt,
} from "./parts";
import { useAppSelector, type JobRun, type Run } from "./store";
import { useAskNow } from "./chat-composer";
import { ReplyMeta } from "./chat-reply";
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
    <Scroller>
      <div className="flex flex-col gap-6" aria-hidden>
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
  return <div className="max-w-[480px] self-end rounded-2xl bg-muted px-4.5 py-3 whitespace-pre-wrap">{text}</div>;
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

/** Whether a failed answer is one the Models and accounts page in Settings fixes: no key, a refused key, an expired login, no brain at all, or a spent allowance another brain could cover. Input: the sentence the turn shows. Output: the answer. */
function brainTrouble(text: string): boolean {
  return /\b(key|brain|models and accounts|sign in|login|allowance)\b/i.test(text);
}

/** Asks a question again that June could not answer. Input: the chat and the question. Output: the button, which waits while another question runs. */
function TryAgain({ chat, question }: { chat: ConversationView; question: string }) {
  const ask = useAskNow();
  const running = useAppSelector((s) => Boolean(s.progress.run));
  return (
    <Button variant="secondary" className="mt-2 rounded-full px-5" disabled={running} onClick={() => void ask(chat.id, { question, conversation_id: chat.id, brain: chat.brain })}>
      Try again
    </Button>
  );
}

/** One turn as it reads in the thread: the user's own words in a bubble, or June's reply as prose with the grey line under it. Input: the turn, the chat it is in, and the question it answers. Output: the turn. */
function ThreadTurn({ turn, chat, question }: { turn: Turn; chat: ConversationView; question?: string }) {
  const openSettingsAt = useOpenSettingsAt();
  if (turn.role === "you") return <Said text={turn.text} />;
  // What the bar showed when the words were typed is for June to read. It is often about something else, so the thread does not show it.
  if (turn.kind === "shown") return null;
  const failed = turn.kind === "error";
  return (
    <div id={`turn-${turn.id}`}>
      <Suspense fallback={<p className="whitespace-pre-wrap">{turnText(turn)}</p>}>
        <ReplyMarkdown text={turnText(turn)} />
      </Suspense>
      {failed ? (
        <div className="flex gap-2">
          {question ? <TryAgain chat={chat} question={question} /> : null}
          {/* A failure the person can fix carries the way to fix it, so the sentence never has to send anyone to a terminal or a file. */}
          {brainTrouble(turnText(turn)) ? (
            <Button variant="ghost" className="mt-2 rounded-full" onClick={() => openSettingsAt("models")}>
              Open models and accounts
            </Button>
          ) : null}
        </div>
      ) : null}
      <ReplyMeta turn={turn} />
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

/** The turns themselves, oldest first, with a rule between one day and the next. Input: the chat, the turns of it to draw, and the moment the day headings are read against. Output: the turns. */
function Turns({ chat, turns, now }: { chat: ConversationView; turns: Turn[]; now: Date }) {
  let lastDay = "";
  let question: string | undefined;
  return (
    <>
      {turns.map((t) => {
        const heading = dayHeading(t.when, now);
        const first = heading && heading !== lastDay;
        if (first) lastDay = heading;
        if (t.role === "you") question = t.text;
        return (
          <Fragment key={t.id}>
            {first ? <DayLine heading={heading} /> : null}
            <ThreadTurn turn={t} chat={chat} question={question} />
          </Fragment>
        );
      })}
    </>
  );
}

/** Everything said in one conversation, oldest first, with a heading between one day and the next and the question in flight at the end. Input: the conversation, whether the daemon answered, whether it has not answered yet, the line to show when it holds nothing, the sentence under that line, the action to offer beside it, and the run in flight when it belongs to this conversation. Output: the scrolling thread, as wide as what it is put in. */
export function Thread({
  view,
  up,
  loading,
  empty,
  hint,
  action,
  run,
  job,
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
  /** Which conversation this is. Opening a different one shows its newest turn rather than the top of it. */
  newest?: string;
}) {
  const now = new Date();
  // A chat opens at its end, so its last turns are drawn at once and the ones above them right after.
  const all = view?.turns ?? [];
  const turns = useDeferredValue(view?.id, "") === view?.id ? all : all.slice(-LAST_TURNS);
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
          <Blank up={up} empty={empty} hint={hint} action={action} />
        </Scroller>
      </>
    );
  }

  return (
    // A thread starts at the top of the pane under the header and grows downwards, the way every other chat window works. A short one leaves the empty space below it rather than floating in the middle of a tall pane, and a long one simply scrolls, with the newest turn last.
    <>
      {announce}
      <Scroller newest={newest} bodyClassName="pb-10">
        <div className="flex flex-col gap-6">
          {view ? <Turns chat={view} turns={turns} now={now} /> : null}
          {run ? <RunTurn run={run} turns={turns} /> : null}
          {job ? <JobBlock job={job} /> : null}
        </div>
      </Scroller>
    </>
  );
}
