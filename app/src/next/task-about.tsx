/** What is behind a task in its opened row on the Work page: the call it came from, what June last said about it, and what can be done with it. */

import { useState } from "react";

import { Button } from "@/components/ui/button";
import type { StepPart } from "../step";
import { stepStage } from "../step";
import { useAllTasksQuery, useConversationQuery, useCreateConversationMutation, useDeleteTaskMutation, useMeetingsQuery, useSetTaskOwnerMutation, useSetTaskStatusMutation, NEW_TASK, type Task, type WorkItem } from "./api";
import { useAskNow } from "./chat-composer";
import { minutesSection, taskContext, taskMeeting, workId } from "./format";
import { ui, useAppDispatch, useAppSelector } from "./store";
import { BUTTONS, PILL, QUIET, type Hands } from "./work-row";
import { WorkingDots } from "./working-dots";

/** The heading in a set of minutes that says what the meeting was about. Must match CoveredHeading in internal/recorder/minutes.go. */
const COVERED = "What the meeting covered";

/** The task an item of the work list stands for, or undefined when it is something else. */
export const useTask = (item: WorkItem): Task | undefined => useAllTasksQuery(undefined, { selectFromResult: ({ data }) => ({ task: data?.find((t) => workId(t) === item.id) }) }).task;

/** The chat a task has of its own. Input: the task, if any. Output: its id once there is one, and what opens it first when there is none, which gives the id, or undefined when the daemon refused. */
export function useTaskChat(task?: Task): { id?: string; open: () => Promise<string | undefined> } {
  const dispatch = useAppDispatch();
  const [create] = useCreateConversationMutation();
  const made = useAppSelector((s) => (task ? s.ui.taskChats[task.id] : undefined));
  const id = task?.conversation_id || made;
  const open = async () => {
    if (id || !task) return id;
    const chat = await create({ title: task.title }).unwrap().catch(() => undefined);
    if (chat) dispatch(ui.taskChatOpened({ taskId: task.id, conversationId: chat.id }));
    return chat?.id;
  };
  return { id, open };
}

/** Asks June to do a task, in the task's own chat. Output: that chat's id if there is one, whether she is on it now, whether she is busy with another question, and the press. */
function useLetJune(task: Task) {
  const dispatch = useAppDispatch();
  const ask = useAskNow();
  const { id: chat, open } = useTaskChat(task);
  const [opening, setOpening] = useState(false);
  const run = useAppSelector((s) => s.progress.run);
  const press = async () => {
    setOpening(true);
    const id = await open();
    setOpening(false);
    if (!id) return void dispatch(ui.noticed({ text: "Could not give June that task", kind: "error" }));
    await ask(id, { question: `Do this for me: ${task.title}`, conversation_id: id, context: taskContext(task) });
  };
  const on = opening || Boolean(run && chat && run.conversationId === chat);
  return { chat, on, busy: Boolean(run) && !on, press };
}

/** Input: the task, its item on the work list, and June's part about it. Output: its source, June's last words on it, and its buttons. */
export function TaskAbout({ task, item, part, hands }: { task: Task; item: WorkItem; part?: StepPart; hands: Hands }) {
  const dispatch = useAppDispatch();
  const { data: meetings = [] } = useMeetingsQuery();
  const [setStatus] = useSetTaskStatusMutation();
  const [setOwner] = useSetTaskOwnerMutation();
  const [remove] = useDeleteTaskMutation();
  const { chat, on, busy, press } = useLetJune(task);
  const { currentData: view } = useConversationQuery(chat ?? "", { skip: !chat });
  const last = view?.turns[view.turns.length - 1];
  const meeting = taskMeeting(meetings, task);
  const covered = minutesSection(meeting?.minutes ?? "", COVERED).slice(0, 6);
  const mine = task.owner === "me";
  const refused = () => dispatch(ui.noticed({ text: "Could not change that task", kind: "error" }));
  const quiet = (words: string, act: () => void) => (
    <Button variant="ghost" className={QUIET} onClick={act}>
      {words}
    </Button>
  );
  // A task just typed has no id the daemon knows yet.
  if (task.id === NEW_TASK) return null;
  return (
    <div className="flex flex-col items-start gap-3">
      {covered.length ? (
        <details className="text-base text-muted-foreground">
          <summary className="w-fit cursor-pointer rounded-sm">What that call covered</summary>
          <ul className="mt-1 list-disc pl-5">
            {covered.map((line) => (
              <li key={line.id}>{[line.lead, line.text].filter(Boolean).join(": ")}</li>
            ))}
          </ul>
        </details>
      ) : null}
      {on ? (
        <p role="status" className="flex items-center gap-3 text-base text-muted-foreground">
          <WorkingDots /> June is on it
        </p>
      ) : last && last.role !== "you" ? (
        <p dir="auto" className="max-h-44 w-full overflow-auto border-l-2 pl-3 text-base wrap-anywhere whitespace-pre-wrap">
          {last.text || last.reason}
        </p>
      ) : null}
      <div className={BUTTONS}>
        {item.state === "done" ? (
          <Button variant="secondary" className={PILL} onClick={() => hands.back(item)}>
            Reopen
          </Button>
        ) : (
          <Button className={PILL} onClick={() => hands.mark(item, "done")}>
            Done
          </Button>
        )}
        {/* June's own step for it, when she has one, stands above with its own button. */}
        {mine && item.state !== "done" && !on && !(part && stepStage(part)) ? (
          <Button variant="secondary" className={PILL} disabled={busy} title={busy ? "June is answering something else" : undefined} onClick={() => void press()}>
            Let June do it
          </Button>
        ) : null}
        {task.source === "noticed" ? quiet(mine ? "Not mine" : "Mine", () => void setOwner({ id: task.id, owner: mine ? "them" : "me" }).unwrap().catch(refused)) : null}
        {task.source === "noticed" ? quiet("Drop it", () => void setStatus({ id: task.id, status: "dropped" }).unwrap().catch(refused)) : quiet("Delete", () => void remove(task.id).unwrap().catch(refused))}
        {chat ? quiet("Its chat", () => dispatch(ui.conversationOpened(chat))) : null}
        {meeting ? quiet("The call", () => dispatch(ui.meetingOpened(meeting.id))) : null}
      </div>
    </div>
  );
}
