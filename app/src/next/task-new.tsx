/** The line under the owner's tasks where a new one is typed. */

import { Input } from "@/components/ui/input";
import { useCreateTaskMutation } from "./api";
import { ui, useAppDispatch, useAppSelector } from "./store";

/** Input: none. Output: the field; Enter adds the task, and one the daemon refuses puts its words back. */
export function NewTask() {
  const dispatch = useAppDispatch();
  const draft = useAppSelector((s) => s.ui.newTask);
  const [createTask] = useCreateTaskMutation();
  const add = () => {
    const title = draft.trim();
    if (!title) return;
    dispatch(ui.taskTyped(""));
    createTask(title)
      .unwrap()
      .catch(() => {
        dispatch(ui.taskTyped(title));
        dispatch(ui.noticed({ text: "Could not add that task", kind: "error" }));
      });
  };
  return (
    <Input
      value={draft}
      placeholder="Add a task"
      aria-label="Add a task"
      className="h-12 rounded-none border-0 border-t border-hairline bg-transparent px-0 text-base shadow-none md:text-base dark:bg-transparent"
      onChange={(e) => dispatch(ui.taskTyped(e.target.value))}
      onKeyDown={(e) => e.key === "Enter" && !e.nativeEvent.isComposing && add()}
    />
  );
}
