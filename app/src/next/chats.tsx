/** One chat as History shows it: its title and who answers it, the turns with the question in flight, and the box where the next one is typed. */

import { useBrainsQuery, useConversationQuery, useConversationsQuery } from "./api";
import { BrainPicker, Scroller } from "./parts";
import { NoBrainPanel } from "./settings";
import { DRAFT_CHAT, useAppSelector } from "./store";
import { Composer } from "./chat-composer";
import { Thread } from "./chat-turn";
import { ChatSuggestions, FIRST_DAY_HINT, useFirstDay } from "./chat-welcome";
import { greeting } from "./format";

export { Composer, Thread };

/** The open chat, or a fresh one. Input: none; both come from the store. Output: the chat beside the list, and its box across the page's foot. */
export function ChatPane() {
  const conversationId = useAppSelector((s) => s.ui.conversationId);
  const chatDraft = useAppSelector((s) => s.ui.chatDraft);
  const run = useAppSelector((s) => s.progress.run);
  const jobs = useAppSelector((s) => s.progress.jobs);
  // A fresh chat shows as though nothing were picked, though conversationId still names the one that was open before it.
  const shownId = chatDraft ? undefined : conversationId;
  const { data: convs = [], isError, isLoading: listLoading } = useConversationsQuery();
  // currentData rather than data: RTK Query keeps the previous chat's result in data, which would show under a fresh one.
  const { currentData: view, isLoading } = useConversationQuery(shownId ?? "", { skip: !shownId });
  const { data: brainList } = useBrainsQuery();
  const brains = brainList?.brains ?? [];
  // Nothing typed can be answered while no brain is signed in, so the pane says so in place of the thread. An empty list is a daemon that said nothing, since a real one always lists every brain it knows.
  const noBrain = brains.length > 0 && !brains.some((b) => b.signed_in);
  const firstDay = useFirstDay();
  const current = convs.find((c) => c.id === shownId);
  // A fresh chat is kept under this name until its first message opens a real one.
  const key = shownId ?? DRAFT_CHAT;

  return (
    <>
      <article className="flex min-h-0 w-full max-w-[660px] min-w-0 flex-col text-[16px] leading-[1.6]">
        <div className="flex min-h-11 shrink-0 items-center justify-between gap-5 pb-4">
          <h1 className="truncate text-title" title={current?.title}>
            {current?.title ?? "New chat"}
          </h1>
          <BrainPicker current={view?.brain ?? current?.brain ?? ""} brains={brains} automatic={brainList?.automatic} />
        </div>
        {noBrain ? (
          <Scroller>
            <NoBrainPanel />
          </Scroller>
        ) : (
          <Thread
            view={view}
            up={!isError}
            loading={isLoading || listLoading}
            empty={shownId ? "Nothing said in this chat yet." : greeting()}
            hint={shownId ? "Ask a question below and June answers from what it has seen and heard." : firstDay ? FIRST_DAY_HINT : "I have been keeping track. What would you like to do?"}
            action={shownId ? undefined : <ChatSuggestions />}
            run={run?.conversationId === key ? run : undefined}
            job={jobs[key]}
            newest={key}
          />
        )}
      </article>
      <Composer conversationId={shownId} draftKey={key} brain={view?.brain} placeholder={shownId ? "Go on with this chat" : undefined} fresh={!shownId} />
    </>
  );
}
