/** One call as History shows it: its minutes, what it left the user to do, what was said with the sound to play, and a box to ask about it. The minutes are stored as markdown, so they are typeset as a document. */

import { useState } from "react";
import { MoreHorizontal } from "lucide-react";

import { Button } from "@/components/ui/button";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "./alert-dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { useDeleteMeetingMutation, useMeetingsQuery, useSettingsQuery, useTasksQuery, type Meeting, type Task } from "./api";
import { Composer } from "./chat-composer";
import { Raised } from "./day-raised";
import { dayHeading, hhmm, meetingLength, meetingTasks, meetingWho, minutesBlocks, minutesLines } from "./format";
import { Minutes } from "./meeting-minutes";
import { Transcript, Unwritten } from "./meeting-transcript";
import { Blank, Scroller } from "./parts";
import { ui, useAppDispatch, useAppSelector } from "./store";

/** The question asked before a recording's write-up is removed, the same as deleting a chat: minutes are written once from audio that may since have been cleared, and there is no undo. Input: the recording, the one to open in its place, and whether the question is being asked. Output: the dialog. */
function DeleteMeeting({ meeting, next, open, onOpenChange }: { meeting?: Meeting; next: string; open: boolean; onOpenChange: (open: boolean) => void }) {
  const dispatch = useAppDispatch();
  const [removeMeeting] = useDeleteMeetingMutation();
  return (
    <AlertDialog open={open} onOpenChange={onOpenChange}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Delete “{meeting?.title}”?</AlertDialogTitle>
          <AlertDialogDescription>This removes the minutes and the open tasks that came from them, and June cannot write them again. The sound and what was said stay on this computer.</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Keep it</AlertDialogCancel>
          <AlertDialogAction
            onClick={() => {
              if (!meeting) return;
              // The next recording in the list is opened by hand: the one showing has just gone, and leaving the screen pointed at it would show a blank document until the list came back.
              void removeMeeting(meeting.id)
                .unwrap()
                .then(() => dispatch(ui.meetingOpened(next)))
                .catch(() => dispatch(ui.noticed({ text: "Could not delete", kind: "error" })));
            }}
          >
            Delete it
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}

/** Which call is open. Input: the calls and the one picked, if any. Output: that one, or the newest. A recording opened before it was written up keeps its place once its minutes give it another id. */
export const meetingPicked = (meetings: Meeting[] = [], id?: string): Meeting | undefined => meetings.find((m) => m.id === id || (id && m.recording === id)) ?? meetings[0];

/** One call as it reads on the page. Input: the call, every task the daemon has (the ones it raised are picked out here), and what a press on Delete does. Output: the document. */
function MeetingView({ meeting, tasks, onDelete }: { meeting: Meeting; tasks: Task[]; onDelete: () => void }) {
  const blocks = minutesBlocks(minutesLines(meeting.minutes ?? "", meeting.title ?? ""));
  const [words, setWords] = useState(false);
  return (
    <>
      <div className="flex items-start justify-between gap-5">
        <h1 className="text-title">{meeting.title || "Recording"}</h1>
        {/* Only a write-up can be deleted, so a call without one has no menu. */}
        {meeting.state ? null : (
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" size="icon-sm" className="shrink-0 text-muted-foreground" aria-label={`More for ${meeting.title}`}>
                <MoreHorizontal />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuItem variant="destructive" onClick={onDelete}>
                Delete
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        )}
      </div>
      <p className="mt-1 text-ui text-muted-foreground">{[dayHeading(meeting.when), hhmm(meeting.when), meetingLength(meeting.duration_s), meetingWho(meeting.attendees)].filter(Boolean).join(" · ")}</p>
      {meeting.state ? (
        <div className="mt-6">
          <Unwritten meeting={meeting} />
        </div>
      ) : null}
      {meeting.has_transcript && meeting.recording ? (
        <Button variant="secondary" size="sm" className="mt-4 rounded-full px-4" onClick={() => setWords(!words)}>
          {!words ? "What was said" : meeting.state ? "Close what was said" : "Back to the minutes"}
        </Button>
      ) : null}
      {words && meeting.recording ? (
        <div className="mt-3">
          <Transcript recording={meeting.recording} sound={Boolean(meeting.has_sound)} />
        </div>
      ) : meeting.state ? null : (
        <div className="mt-6">
          <Minutes blocks={blocks} />
        </div>
      )}
      <Raised title="What you owe from this" tasks={meetingTasks(tasks, meeting)} />
    </>
  );
}

/** The open call beside the list, and its box across the page's foot. */
export function MeetingPane() {
  const meetingId = useAppSelector((s) => s.ui.meetingId);
  const recording = useAppSelector((s) => s.progress.recording);
  const { data: meetings = [], isError, isLoading } = useMeetingsQuery();
  const { data: tasks = [] } = useTasksQuery();
  const { data: daemon } = useSettingsQuery();
  const [asking, setAsking] = useState(false);
  const selected = meetingPicked(meetings, meetingId);
  // The daemon says when a recording starts and stops, and the list has it only once it is written down.
  const none = recording ? "June is recording a call." : recording === false ? "The call is recorded and is being written down." : "No calls recorded yet.";

  return (
    <>
      <article className="flex min-h-0 w-full max-w-[660px] min-w-0 flex-col text-[16px] leading-[1.6]">
        <Scroller key={selected?.id} bodyClassName={selected ? "pb-10" : "flex"}>
          {selected ? (
            <MeetingView key={selected.recording || selected.id} meeting={selected} tasks={tasks} onDelete={() => setAsking(true)} />
          ) : (
            <Blank
              up={!isError}
              loading={isLoading}
              empty={none}
              // Off holds at once and Ask only from the daemon's next start, so meetings_offer decides "off" and the two together decide "not yet".
              hint={
                daemon?.meetings_offer === "off" || (daemon?.meetings_offer === undefined && daemon?.meetings_enabled === false)
                  ? "June is set not to offer to record calls. Start a recording from the tray, or have June ask to record calls in Settings, and the minutes land here."
                  : daemon?.meetings_enabled === false
                    ? "June starts offering to record calls the next time it starts. Until then, start a recording from the tray, and the minutes land here."
                    : "When June notices a call it offers to record it, or start one from the tray. The minutes land here once it has written them up."
              }
            />
          )}
        </Scroller>
      </article>
      <Composer
        draftKey={`call:${selected?.id ?? ""}`}
        fresh
        placeholder={selected ? "Ask about this call" : undefined}
        context={selected && `This is about the user's recorded call "${selected.title || "Recording"}" of ${dayHeading(selected.when)}, ${hhmm(selected.when)}.`}
      />
      <DeleteMeeting meeting={selected} next={meetings.find((m) => m.id !== selected?.id)?.id ?? ""} open={asking} onOpenChange={setAsking} />
    </>
  );
}
