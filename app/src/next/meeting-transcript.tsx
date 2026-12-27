/** What a meeting's page holds beside its minutes: who said what, with the recording played from the line pressed, and how a recording without minutes stands. */

import { useEffect, useRef, useState } from "react";
import { Play, Square } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { useRetryRecordingMutation, useTranscriptQuery, type Meeting, type RecordingState, type TranscriptLine } from "./api";
import { clockIn } from "./format";
import { useOpenSettingsAt } from "./parts";
import { useSound } from "./sound";
import { ui, useAppDispatch } from "./store";

/** How many more lines are drawn each time the end of the drawn ones comes near. */
const MORE_LINES = 60;

/** Who a line is from, in words. Input: the recorder's label for it. */
function speakerName(label: string): string {
  const [side, voice] = label.split(":S");
  if (side === "me") return "You";
  if (side === "room") return voice ? `Near you, voice ${voice}` : "Near you";
  return voice ? `Voice ${voice}` : "On the call";
}

/** One line: its time, who said it and the words. Input: the line, whether it is the one being heard, and what a press does, undefined when no sound is kept. */
function Said({ line, on, onPress }: { line: TranscriptLine; on: boolean; onPress?: () => void }) {
  const unheard = line.speaker === "unheard";
  const time = clockIn(line.at_s);
  return (
    <li
      // Marking words to copy them ends in a click too, which must not start the sound.
      onClick={onPress && (() => window.getSelection()?.isCollapsed !== false && onPress())}
      className={`group grid grid-cols-[4.25rem_1fr] rounded-md px-2 py-2 ${onPress ? "cursor-pointer hover:bg-hover" : ""} ${on ? "bg-selected" : ""}`}
    >
      {onPress ? (
        <button
          type="button"
          aria-pressed={on}
          aria-label={on ? "Stop" : `Play from ${time}`}
          onClick={(e) => (e.stopPropagation(), onPress())}
          className="flex h-[1.6em] items-center gap-1 self-start rounded-sm text-meta tabular-nums text-muted-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          {on ? <Square className="size-3 fill-current text-primary" /> : <Play className="size-3 opacity-0 group-hover:opacity-100 group-focus-within:opacity-100" />}
          {time}
        </button>
      ) : (
        <span className="text-meta tabular-nums text-muted-foreground">{time}</span>
      )}
      {unheard ? (
        <p className="text-muted-foreground">Somebody spoke here and June did not catch it.</p>
      ) : (
        <div>
          <div className="text-meta font-medium">{speakerName(line.speaker)}</div>
          <p>{line.text}</p>
        </div>
      )}
    </li>
  );
}

/** A recording's transcript. Input: the recording and whether its sound is kept. Output: its lines, more of them as the reader nears the last one drawn. Pressing a line plays from it, and pressing the one being heard stops. */
export function Transcript({ recording, sound }: { recording: string; sound: boolean }) {
  const { data: lines, isError } = useTranscriptQuery(recording);
  const { at, play, stop } = useSound(recording);
  const [pressed, setPressed] = useState(0);
  const [drawn, setDrawn] = useState(MORE_LINES);
  const end = useRef<HTMLDivElement>(null);
  const more = !!lines && lines.length > drawn;
  useEffect(() => {
    if (!end.current) return;
    const seen = new IntersectionObserver((e) => e.some((x) => x.isIntersecting) && setDrawn((n) => n + MORE_LINES), {
      root: end.current.closest("[data-slot=scroll-area-viewport]"),
      rootMargin: "800px",
    });
    seen.observe(end.current);
    return () => seen.disconnect();
  }, [more, drawn]);

  if (isError) return <p className="text-muted-foreground">June could not read what was said.</p>;
  if (!lines) return <Skeleton className="h-24 w-full" />;
  // The line being heard is the last one begun. Two can begin in the same second, and then it is the one pressed.
  const begun = at === undefined ? -1 : lines.filter((l) => l.at_s <= at).length - 1;
  const heard = begun >= 0 && lines[begun].at_s === lines[pressed]?.at_s ? pressed : begun;
  return (
    <>
      <ol aria-label="Transcript" className="-mx-2 flex flex-col">
        {lines.slice(0, drawn).map((l, i) => (
          <Said
            key={i}
            line={l}
            on={i === heard}
            onPress={
              sound
                ? () => {
                    if (i === heard) return stop();
                    setPressed(i);
                    play(l.at_s);
                  }
                : undefined
            }
          />
        ))}
      </ol>
      {more ? <div ref={end} aria-hidden /> : null}
    </>
  );
}

/** What a recording without minutes says about itself. */
const STANDS: Record<Exclude<RecordingState, "">, string> = {
  writing: "June is writing this up.",
  soon: "June will write this up in a few minutes.",
  charger: "June will write this up once this computer is plugged in.",
  setup: "June kept the sound, and writes this up once meeting transcripts are set up.",
  no_minutes: "June wrote down what was said but could not write the minutes.",
  no_transcript: "June kept the sound but could not turn it into words.",
  silent: "June heard nobody speak in this recording.",
};

/** The words above for this recording and the one press that helps: another try, or setting transcripts up. A recording June has only the sound of can be listened to. Input: the recording. */
export function Unwritten({ meeting }: { meeting: Meeting }) {
  const dispatch = useAppDispatch();
  const openSettingsAt = useOpenSettingsAt();
  const [retry] = useRetryRecordingMutation();
  const { at, play, stop } = useSound(meeting.recording ?? "");
  if (!meeting.state) return null;
  const again = () => {
    retry(meeting.recording ?? "")
      .unwrap()
      .catch(() => dispatch(ui.noticed({ text: "Could not try again", kind: "error" })));
  };
  return (
    <div>
      <p role="status">{[STANDS[meeting.state], meeting.why].filter(Boolean).join(" ")}</p>
      <div className="mt-3 flex gap-2 empty:hidden">
        {meeting.can_retry ? <Button variant="outline" size="sm" onClick={again}>{meeting.state === "soon" || meeting.state === "charger" ? "Write it up now" : "Try again"}</Button> : null}
        {meeting.state === "setup" ? <Button variant="outline" size="sm" onClick={() => openSettingsAt("features")}>Set up transcripts</Button> : null}
        {meeting.has_sound && !meeting.has_transcript ? (
          <Button variant="ghost" size="sm" className="first:-ml-2.5" onClick={() => (at === undefined ? play(0) : stop())}>
            {at === undefined ? <Play /> : <Square />}
            {at === undefined ? "Listen" : `Stop · ${clockIn(at)}`}
          </Button>
        ) : null}
      </div>
    </div>
  );
}
