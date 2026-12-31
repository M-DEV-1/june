/** What an item on the Work page is about, in the card and in an opened row alike. */

import { verdictOf } from "../actions";
import { askedParts } from "../box";
import { repeats } from "./format";
import { stepStage } from "../step";
import type { PagePart, WorkItem } from "./api";
import { Step } from "./step";
import type { Hands } from "./work-row";

/** Input: the item, June's part about it, and whether its row already shows the whole question. Output: its question in its own words, what June or her review says about it, the whole message or the rest of the question behind a fold, and the step she offers on it. */
export function About({ item, part, asked = false, hands }: { item: WorkItem; part?: PagePart; asked?: boolean; hands: Hands }) {
  const subject = part?.text ?? item.title;
  const question = item.question ?? "";
  // A question that mostly says its subject again is behind the fold; a command that needs a yes always shows.
  const [shown, before] = asked ? ["", ""] : !item.allow && repeats(question, subject) ? ["", question] : askedParts(question, subject, item.allow);
  // A review shows its verdict and what must be fixed where another item shows what it is about and its question.
  const verdict = item.review ? verdictOf(item.review) : undefined;
  const says = verdict?.says ?? part?.about;
  // It stands open when it holds the answer to the owner's question, when June has written nothing about it, or when it is all there is to read of a session June cannot reach.
  const open = item.answered || !part?.about || (item.source === "session" && !item.say);
  const [fold, words] = item.message && !verdict ? ["The whole message", item.message] : verdict ? ["Where and how to fix them", verdict.rest] : [shown ? "The rest of what it asked" : "What it asked", before];
  return (
    <>
      {shown && !verdict ? <blockquote className="mt-2 border-l-2 border-hairline-strong pl-3 text-base text-pretty wrap-anywhere whitespace-pre-wrap text-muted-foreground">{shown}</blockquote> : null}
      {says ? <p className="mt-2 text-base text-pretty wrap-anywhere whitespace-pre-line">{says}</p> : null}
      {verdict?.points.length ? (
        <ul className="mt-2 list-disc pl-5 text-base text-pretty wrap-anywhere">
          {verdict.points.map((p) => (
            <li key={p}>{p}</li>
          ))}
        </ul>
      ) : null}
      {words ? (
        <details className="mt-2 text-base text-muted-foreground" open={words === item.message && open}>
          <summary className="w-fit cursor-pointer rounded-sm">{fold}</summary>
          <p className="max-h-80 overflow-auto pt-2 text-pretty wrap-anywhere whitespace-pre-wrap">{words}</p>
        </details>
      ) : null}
      {part && stepStage(part) ? (
        <div className="mt-3">
          <Step part={part} shown={!!item.message} second onDone={() => hands.mark(item, "done")} onTell={(lacks) => hands.aim(item, lacks)} />
        </div>
      ) : null}
    </>
  );
}
