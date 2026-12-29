/** A step June offers, on the main page: its button, then her dots and words while she does it, then what came of it, all in the same place. */

import { useState } from "react";

import { Button } from "@/components/ui/button";
import { IN_WORDS } from "../actions";
import { AT_WORK, stageLacks, stepPress, stepStage, type Ready } from "../step";
import type { PagePart } from "./api";
import { MAIN, QUIET, Recent, usePosted } from "./work-row";
import { WorkingDots } from "./working-dots";

const PILL = "h-auto min-h-10 rounded-full px-4 py-2 text-base whitespace-normal";

/** One step. Input: the page's part, whether another button on the card is the first one, and what Done, Not now and an answer in words do. Output: nothing for a part without a step; otherwise the filled button, then June's dots with the step's words, then her note and the text with Copy and Done, or one sentence and a way to try again. */
export function Step({ part, shown, second = false, onDone, onLater, onTell }: { part: PagePart; /** The card already shows the session's whole message. */ shown?: boolean; second?: boolean; onDone: () => void; onLater?: () => void; onTell: (lacks: Ready) => void }) {
  const posted = usePosted(202);
  // Counts presses, so the stage is read again as soon as one is made.
  const [, setPressed] = useState(0);
  const [refused, setRefused] = useState("");
  const [copied, setCopied] = useState(false);
  const stage = stepStage(part);
  if (!stage) return null;
  const later = onLater ? (
    <Button variant="ghost" className={QUIET} onClick={onLater}>
      Not now
    </Button>
  ) : null;
  if (stage.at === "running")
    return (
      <p role="status" className="flex min-h-10 items-center gap-3 text-base text-muted-foreground">
        <WorkingDots label="June is working" />
        {stage.label || AT_WORK}
      </p>
    );
  if (stage.at === "ready")
    return (
      <div role="status" className="flex w-full max-w-[640px] flex-col items-start gap-2">
        {stage.ready.note ? <p className="text-base text-pretty text-muted-foreground">{stage.ready.note}</p> : null}
        {stage.ready.text ? <p className="max-h-44 w-full overflow-auto rounded-lg border border-hairline-strong bg-card px-3 py-2 text-base text-pretty whitespace-pre-wrap">{stage.ready.text}</p> : null}
        <div className="flex items-center gap-2">
          {stage.ready.text ? (
            <Button className={`${PILL} ${MAIN}`} onClick={() => void navigator.clipboard.writeText(stage.ready.text).then(() => setCopied(true))}>
              {copied ? "Copied" : "Copy"}
            </Button>
          ) : null}
          {/* With no text to use, nothing is finished yet. */}
          {stage.ready.text ? (
            <Button variant="secondary" className={PILL} onClick={onDone}>
              Done
            </Button>
          ) : null}
          {stageLacks(stage) ? (
            <Button variant="secondary" className={PILL} onClick={() => onTell(stage.ready)}>
              {IN_WORDS}
            </Button>
          ) : null}
          {later}
        </div>
      </div>
    );
  const failed = stage.at === "failed";
  const go = () => {
    setRefused("");
    void stepPress(part.item, stage.label, posted).then((says) => (says ? setRefused(says) : setPressed((n) => n + 1)));
    setPressed((n) => n + 1);
  };
  return (
    <div className="flex flex-col items-start gap-2">
      {failed || refused ? (
        <p role="alert" className="text-base text-pretty">
          {failed ? stage.says : refused}
        </p>
      ) : null}
      {refused && part.offer?.kind === "open" ? <Recent id={part.item} turns={!shown} /> : null}
      <div className="flex flex-wrap items-center gap-2">
        <Button variant={failed || second ? "secondary" : "default"} className={`${PILL} ${failed || second ? "" : MAIN}`} onClick={go}>
          {failed ? "Try again" : stage.label}
        </Button>
        {later}
      </div>
      {/* What the press starts, small, so the label can stay short. */}
      {stage.at === "offer" ? <p className="max-w-[52ch] text-ui text-pretty text-muted-foreground">{stage.goal}</p> : null}
    </div>
  );
}
