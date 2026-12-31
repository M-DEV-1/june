/** The window itself: the row at the top, the page under it, and the three things that sit above every page: the jump-to palette, the rename box and the question before a delete. Ctrl+K opens the palette and Escape gives up whatever is half-done; each page binds the keys of its own. Until GET /setup says first-run setup is done, setup takes the whole window instead (onboarding.tsx), as does the screen shown while the daemon restarts; the strip offering a newer June (update.tsx) and the one saying June is paused (pause.tsx) sit under the top row on every page. */

import { useCallback, useEffect, useState } from "react";
import { useStore } from "react-redux";

import { Button } from "@/components/ui/button";
import { Command, CommandDialog, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from "@/components/ui/command";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { TooltipProvider } from "@/components/ui/tooltip";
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
import {
  errorStatus,
  juneApi,
  refreshToken,
  useConversationsQuery,
  useDaysQuery,
  useDeleteConversationMutation,
  useMeetingsQuery,
  useRenameConversationMutation,
  useSetupQuery,
} from "./api";
import { shortWhen } from "./format";
import { useOpenAtOnShow } from "./openAt";
import { OPENED_MS } from "./parts";
import { onNoticeClosed } from "../shared/notice";
import { HistoryScreen } from "./history";
import { WorkScreen } from "./work";
import { TasksScreen } from "./tasks";
import { Onboarding, RestartScreen, useFirstQuestionAfterRestart } from "./onboarding";
import { RoutinesScreen } from "./routines";
import { SettingsScreen } from "./settings";
import { TopBar } from "./top-bar";
import { UpdateBanner } from "./update";
import { PausedBanner } from "./pause";
import { applyTheme } from "../shared/theme";
import { conversationsUi, escaped, settings, ui, useAppDispatch, useAppSelector, type OldPlace, type Place, type RootState } from "./store";

/** How often GET /setup is asked again while it has not answered at all — the daemon still starting, on a fresh install's first open — so the window moves onto setup the moment it can say whether setup is needed. */
const SETUP_RETRY_MS = 2000;

/** What the other pages open on, fetched once the window is up, so none of them opens on a wait. What only a page inside Settings reads is fetched when the owner points at Settings (top-bar.tsx). */
const AHEAD = ["settings", "allTasks", "routines", "brains"] as const;

/** How long after the window was shown another showing reads nothing again. */
const SHOWN_AGAIN_MS = 2000;

/** What the palette offers besides the chats: the pages, and the parts of them that were pages of their own. */
const PAGES: { place: Place | OldPlace; label: string }[] = [
  { place: "work", label: "Work" },
  { place: "tasks", label: "Everything" },
  { place: "history", label: "History" },
  { place: "meetings", label: "Calls" },
  { place: "days", label: "Days" },
  { place: "settings", label: "Settings" },
  { place: "routines", label: "What June does on its own" },
];

/** The page showing. Tasks and Routines stand in for Work's Everything list and for Settings' own page about them until those are built. */
function Screen() {
  const place = useAppSelector((s) => s.ui.place);
  const workAll = useAppSelector((s) => s.ui.workAll);
  const own = useAppSelector((s) => s.ui.settingsPage === "own");
  if (place === "history") return <HistoryScreen />;
  if (place === "settings") return own ? <RoutinesScreen /> : <SettingsScreen />;
  return workAll ? <TasksScreen /> : <WorkScreen />;
}

/** The whole window. Input: none. Output: the top row, the page showing, and the three overlays. */
export default function App() {
  const dispatch = useAppDispatch();
  // One field at a time rather than the whole ui slice, and never the search text: the whole window re-rendered on every letter typed into a search field, which made typing the slowest thing in it.
  const conversationId = useAppSelector((s) => s.ui.conversationId);
  const paletteOpen = useAppSelector((s) => s.ui.paletteOpen);
  const store = useStore<RootState>();
  const { renamingId, draftTitle, confirmingDeleteId } = useAppSelector((s) => s.conversations);
  const theme = useAppSelector((s) => s.settings.theme);
  const restart = useAppSelector((s) => s.setup.restart);
  useOpenAtOnShow();
  useEffect(() => onNoticeClosed((closed) => {
    const { liveNotice } = store.getState().ui;
    if (liveNotice && closed(liveNotice)) dispatch(ui.liveNoticeSet(undefined));
  }), [store, dispatch]);

  const [setupUnanswered, setSetupUnanswered] = useState(true);
  const { data: setup, error: setupError } = useSetupQuery(undefined, { pollingInterval: setupUnanswered ? SETUP_RETRY_MS : 0 });
  // Any HTTP answer settles it, a 404 from a daemon too old to have setup included, which reads as setup long finished — except a refusal of this window's key, which the next try (reading the token afresh) may well get past.
  const setupStatus = errorStatus(setupError);
  const setupAnswered = setup !== undefined || (setupStatus !== undefined && setupStatus !== 401 && setupStatus !== 403);
  if (setupAnswered === setupUnanswered) setSetupUnanswered(!setupAnswered);
  const onboarding = setup?.done === false;
  // Until GET /setup has answered once the window cannot tell setup from Chats, and drawing Chats first would flash it in front of a fresh install's first screen. A daemon that is not there at all fails instead of answering, and then Chats draws with its own "Nothing is answering".
  const deciding = setup === undefined && setupError === undefined;
  // Setup and the restart screen cover the whole window, so the keys that walk the screen underneath it are not bound while either is up.
  const covered = Boolean(restart) || onboarding || deciding;
  // A restart takes the window down with it, so the first question setup ended on is asked here, by whichever window comes back. A feature's download needs nothing of the kind: the daemon keeps its queue in state.json and takes it up again itself (resume in internal/components).
  useFirstQuestionAfterRestart(setup?.done === true, Boolean(restart));

  const { data: convs = [] } = useConversationsQuery();
  // Kept for as long as the window is open, so History opens on them and a notice about a call has them read again.
  useDaysQuery();
  useMeetingsQuery();
  const [rename] = useRenameConversationMutation();
  const [remove] = useDeleteConversationMutation();

  const readAhead = useCallback(() => AHEAD.forEach((q) => dispatch(juneApi.util.prefetch(q, undefined, {}))), [dispatch]);
  const settled = setup?.done === true;
  useEffect(() => {
    if (!settled) return;
    const id = setTimeout(readAhead, OPENED_MS);
    return () => clearTimeout(id);
  }, [settled, readAhead]);

  // The daemon writes a new token whenever it restarts, and it restarts this window as its child, so the token is read again every time the window is shown and everything on screen is read again with it.
  // Showing a window makes several of these events at once and a new page has just read everything, so one within SHOWN_AGAIN_MS of the last reads nothing.
  useEffect(() => {
    let last = Date.now();
    const onShown = () => {
      if (document.visibilityState !== "visible" || Date.now() - last < SHOWN_AGAIN_MS) return;
      last = Date.now();
      void refreshToken().then(() => dispatch(juneApi.util.invalidateTags(["Conversation", "Task", "Day", "Meeting", "Settings", "Brain", "Usage", "Tracker", "Setup", "Component", "Update", "Work", "Rules"]))).then(readAhead);
    };
    document.addEventListener("visibilitychange", onShown);
    window.addEventListener("focus", onShown);
    return () => {
      document.removeEventListener("visibilitychange", onShown);
      window.removeEventListener("focus", onShown);
    };
  }, [dispatch, readAhead]);

  // Stamps the theme on the root element, which is what every colour token in index.css keys off. A stale resolution (see applyTheme's own themeAsk guard) comes back undefined and is not dispatched, so it cannot overwrite what a later, already-landed choice put in the store.
  useEffect(() => {
    void applyTheme(theme).then((r) => {
      if (r) dispatch(settings.themeResolved(r));
    });
  }, [theme, dispatch]);

  useEffect(() => {
    if (covered) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "k" && (e.ctrlKey || e.metaKey)) {
        e.preventDefault();
        dispatch(ui.paletteToggled(undefined));
        return;
      }
      if (e.key === "Escape") dispatch(escaped());
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [dispatch, covered]);

  const renaming = convs.find((c) => c.id === renamingId);
  const deleting = convs.find((c) => c.id === confirmingDeleteId);
  // The confirmation keeps naming the chat while it fades out: deleting goes undefined the instant it is answered, and the closing dialog read “”? for the length of its animation.
  const [deletingTitle, setDeletingTitle] = useState("");
  if (deleting && deleting.title !== deletingTitle) setDeletingTitle(deleting.title);
  const now = new Date();

  /** Writes a new title, and says on one line when the daemon would not take it. */
  const saveTitle = async () => {
    const title = draftTitle.trim();
    if (!renamingId || !title) return;
    dispatch(conversationsUi.renameEnded());
    try {
      await rename({ id: renamingId, title }).unwrap();
    } catch {
      dispatch(ui.noticed({ text: "Could not rename", kind: "error" }));
    }
  };

  /** Removes a conversation and, when it was the one open, moves to the next one the daemon still lists rather than leaving the pane pointed at turns that no longer have a conversation. Deleting the last one leaves no next, and an empty draft is what the window opens then: merely clearing conversationId would have History's own "open the newest chat" effect put the deleted id straight back, off the list RTK Query is still holding while its refetch is in flight, and the composer would go on posting to a conversation the daemon no longer has. A delete that does not go through leaves the row where it was, because the store still holds it, and says so on one line. */
  const confirmDelete = async () => {
    const id = confirmingDeleteId;
    if (!id) return;
    const next = convs.find((c) => c.id !== id)?.id;
    dispatch(conversationsUi.deleteConfirmed(undefined));
    try {
      await remove(id).unwrap();
      if (id === conversationId) dispatch(next ? ui.conversationOpened(next) : ui.chatDraftOpened());
    } catch {
      dispatch(ui.noticed({ text: "Could not delete", kind: "error" }));
    }
  };

  if (restart) {
    return (
      <TooltipProvider delayDuration={300}>
        <RestartScreen why={restart.why} slow={restart.slow} failed={restart.failed} />
      </TooltipProvider>
    );
  }
  if (onboarding) {
    return (
      <TooltipProvider delayDuration={300}>
        <Onboarding setup={setup} />
      </TooltipProvider>
    );
  }
  if (deciding) return <div className="h-svh bg-background" />;

  return (
    <TooltipProvider delayDuration={300}>
      {/* The window is exactly as tall as the desktop gives it and never grows past that: every page inside scrolls its own reading region. */}
      <div className="flex h-svh flex-col overflow-hidden bg-background">
        <TopBar />
        <UpdateBanner />
        <PausedBanner />
        <main className="flex min-h-0 flex-1 flex-col">
          <Screen />
        </main>

        <CommandDialog open={paletteOpen} onOpenChange={(open) => dispatch(ui.paletteToggled(open))} title="Jump to a chat or a page" description="Search every chat by title, and every screen by name">
          <Command>
            <CommandInput placeholder="Search chats" />
            <CommandList>
              <CommandEmpty>Nothing by that name.</CommandEmpty>
              <CommandGroup heading="Go to">
                {PAGES.map((p) => (
                  <CommandItem
                    key={p.place}
                    value={`page ${p.label}`}
                    onSelect={() => {
                      dispatch(ui.placeShown(p.place));
                      dispatch(ui.paletteToggled(false));
                    }}
                  >
                    {p.label}
                  </CommandItem>
                ))}
              </CommandGroup>
              <CommandGroup heading="Chats">
                {convs.map((c) => (
                  <CommandItem key={c.id} value={`${c.title} ${c.id}`} onSelect={() => dispatch(ui.conversationOpened(c.id))}>
                    <span className="truncate" title={c.title}>
                      {c.title}
                    </span>
                    <span className="ml-auto shrink-0 text-meta text-muted-foreground">{shortWhen(c.updated, now)}</span>
                  </CommandItem>
                ))}
              </CommandGroup>
            </CommandList>
          </Command>
        </CommandDialog>

        <Dialog open={Boolean(renaming)} onOpenChange={(open) => !open && dispatch(conversationsUi.renameEnded())}>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>Rename chat</DialogTitle>
              <DialogDescription>A chat needs a title.</DialogDescription>
            </DialogHeader>
            <Input
              value={draftTitle}
              aria-label="New title"
              autoFocus
              onChange={(e) => dispatch(conversationsUi.draftTitleTyped(e.target.value))}
              onKeyDown={(e) => {
                if (e.key !== "Enter") return;
                e.preventDefault();
                void saveTitle();
              }}
            />
            <DialogFooter>
              <Button variant="ghost" onClick={() => dispatch(conversationsUi.renameEnded())}>
                Cancel
              </Button>
              <Button disabled={!draftTitle.trim()} onClick={() => void saveTitle()}>
                Rename
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>

        <AlertDialog open={Boolean(deleting)} onOpenChange={(open) => !open && dispatch(conversationsUi.deleteConfirmed(undefined))}>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>Delete “{deleting?.title ?? deletingTitle}”?</AlertDialogTitle>
              <AlertDialogDescription>This removes the chat and every turn said in it. There is no undo.</AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>Keep it</AlertDialogCancel>
              <AlertDialogAction onClick={() => void confirmDelete()}>Delete</AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      </div>
    </TooltipProvider>
  );
}
