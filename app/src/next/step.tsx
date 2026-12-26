/** A step June offers, on the main page: its button, then her dots and words while she does it, then what came of it, all in the same place. */

import { useState } from "react";

import { Button } from "@/components/ui/button";
import { AT_WORK, stepPress, stepStage } from "../step";
import { errorStatus, useStepWorkMutation, type PagePart } from "./api";
import { MAIN } from "./work-row";
import { WorkingDots } from "./working-dots";

const PILL = "h-auto min-h-10 rounded-full px-4 py-2 text-base whitespace-normal";

/** One step. Input: the page's part, what stands beside the button before it is pressed, and what Done does. Output: nothing for a part without a step; otherwise the filled button, then June's dots with the step's words, then her note and the text with Copy and Done, or one sentence and a way to try again. */
export function Step({ part, beside, onDone }: { part: PagePart; beside?: React.ReactNode; onDone: () => void }) {
  const [post] = useStepWorkMutation();
  // Counts presses, so the stage is read again as soon as one is made.
  const [, setPressed] = useState(0);
  const [refused, setRefused] = useState(false);
  const [copied, setCopied] = useState(false);
  const stage = stepStage(part);
  if (!stage) return null;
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
          <Button variant="secondary" className={PILL} onClick={onDone}>
            Done
          </Button>
        </div>
      </div>
    );
  const failed = stage.at === "failed";
  const go = () => {
    setRefused(false);
    void stepPress(part.item, stage.label, (path, body) => post({ path, body }).unwrap().then(() => 202, (e) => errorStatus(e) ?? 0)).then((ok) => (ok ? setPressed((n) => n + 1) : setRefused(true)));
    setPressed((n) => n + 1);
  };
  return (
    <div className="flex flex-col items-start gap-2">
      {failed || refused ? (
        <p role="alert" className="text-base text-pretty">
          {failed ? stage.says : "June could not start that."}
        </p>
      ) : null}
      <div className="flex flex-wrap items-center gap-2">
        <Button variant={failed ? "secondary" : "default"} className={`${PILL} ${failed ? "" : MAIN}`} onClick={go}>
          {failed ? "Try again" : stage.label}
        </Button>
        {beside}
      </div>
      {/* What the press starts, small, so the label can stay short. */}
      {stage.at === "offer" ? <p className="max-w-[52ch] text-ui text-pretty text-muted-foreground">{stage.goal}</p> : null}
    </div>
  );
}
