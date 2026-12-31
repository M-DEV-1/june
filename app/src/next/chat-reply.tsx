/** What sits under one of June's replies in the thread: the grey line saying when it was said and what it read, folded away behind a click. */

import { useState } from "react";

import { toolsDid } from "../state";
import type { Evidence, Turn } from "./api";
import { hhmm, keyed } from "./format";
import { ui, useAppDispatch, useAppSelector } from "./store";

/** The quotes behind an answer: for each, the source and when it was on one grey line, and the words themselves under it. */
function Quotes({ evidence }: { evidence: Evidence[] }) {
  return (
    <div className="mt-3 flex flex-col gap-2">
      {keyed(evidence, (e) => `${e.title}\n${e.meta}\n${e.body}`).map(({ key, item: e }) => (
        <div key={key} className="rounded-md bg-sunken px-3 py-2">
          <div className="flex justify-between gap-3 text-meta text-muted-foreground">
            <span className="truncate" title={e.title}>
              {e.title}
            </span>
            {/* "meeting · 3 Sep" is a label for where the quote came from, not a machine-readable time, so it is not a <time>. */}
            <span className="shrink-0">{e.meta}</span>
          </div>
          <p className="mt-1 line-clamp-6 text-read whitespace-pre-line">{e.body}</p>
        </div>
      ))}
    </div>
  );
}

/** The grey line under a reply. */
const LINE = "mt-1.5 flex flex-wrap items-center gap-x-5 text-ui text-muted-foreground";

/** How a word under a reply that can be pressed looks. */
const WORD = "rounded-sm py-1 outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring";

/** The word that folds a reply's sources, or a failed ask's whole message, away and back. Input: the word, whether the block shows, the id of the block, and what a press does. */
function Fold({ label, open, controls, onToggle }: { label: string; open: boolean; controls: string; onToggle: () => void }) {
  return (
    // The block is only named while it is drawn, since a closed one is not in the document.
    <button type="button" aria-expanded={open} aria-controls={open ? controls : undefined} onClick={onToggle} className={WORD}>
      {label}
    </button>
  );
}

/** Copies some text, and says what came of it for a moment, for a reply and for a code block in one. Input: what reads the text at the press, and how the word looks. */
export function CopyWord({ text, className }: { text: (button: HTMLButtonElement) => string; className: string }) {
  const [said, setSaid] = useState("Copy");
  const copy = (button: HTMLButtonElement) => {
    const say = (word: string) => {
      setSaid(word);
      setTimeout(() => setSaid("Copy"), 1600);
    };
    // A WebKitGTK webview off a secure origin has no navigator.clipboard, which is then said like any other refusal.
    void Promise.resolve(text(button))
      .then((words) => navigator.clipboard.writeText(words))
      .then(() => say("Copied"), () => say("Could not copy"));
  };
  return (
    <button type="button" onClick={(e) => copy(e.currentTarget)} className={className}>
      {said}
    </button>
  );
}

/** What a failed ask says under it: the time, and the provider's own message folded away when it says something the reason above does not. */
function ErrorMeta({ turn }: { turn: Turn }) {
  const dispatch = useAppDispatch();
  const open = useAppSelector((s) => s.ui.openRails.includes(turn.id));
  const text = (turn.text ?? "").trim();
  const foldable = text.length > 0 && text !== (turn.reason ?? "").trim();
  return (
    <>
      <div className={LINE}>
        <span>{hhmm(turn.when)} · could not answer</span>
        {foldable ? <Fold label="The whole message" open={open} controls={`fold-${turn.id}`} onToggle={() => dispatch(ui.railToggled(turn.id))} /> : null}
      </div>
      {foldable && open ? (
        <pre id={`fold-${turn.id}`} className="mt-2 max-h-[220px] overflow-auto rounded-md bg-sunken p-3 font-mono text-meta whitespace-pre-wrap">
          {turn.text}
        </pre>
      ) : null}
    </>
  );
}

/** What an answer says under it: the time and what June did for it, Copy, and the quotes behind it folded away. */
function AnswerMeta({ turn }: { turn: Turn }) {
  const dispatch = useAppDispatch();
  const open = useAppSelector((s) => s.ui.openRails.includes(turn.id));
  const evidence = turn.evidence ?? [];
  const did = toolsDid(turn.tools ?? []);
  return (
    <>
      <div className={LINE}>
        <span>
          {hhmm(turn.when)}
          {did ? ` · ${did}` : ""}
        </span>
        <CopyWord text={() => turn.text} className={WORD} />
        {evidence.length ? <Fold label={`${evidence.length} source${evidence.length === 1 ? "" : "s"}`} open={open} controls={`fold-${turn.id}`} onToggle={() => dispatch(ui.railToggled(turn.id))} /> : null}
      </div>
      {evidence.length && open ? (
        <div id={`fold-${turn.id}`}>
          <Quotes evidence={evidence} />
        </div>
      ) : null}
    </>
  );
}

/** What sits under one of June's replies. Input: the turn. Output: the grey line and what it folds. */
export function ReplyMeta({ turn }: { turn: Turn }) {
  return turn.kind === "error" ? <ErrorMeta turn={turn} /> : <AnswerMeta turn={turn} />;
}
