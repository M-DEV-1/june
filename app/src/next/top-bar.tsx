/** The one quiet row at the top of every page: Work, History and Settings on the left, the newest thing there is to say in the middle, and June's face with what June is doing on the right. */

import { useEffect } from "react";

import { Button } from "@/components/ui/button";
import { closeNotice } from "../shared/notice";
import { juneApi, useActOnNoticeMutation, useConversationsQuery } from "./api";
import { useJuneState } from "./face";
import { openTarget, parseTarget } from "./openAt";
import { PauseControl, usePaused } from "./pause";
import { ui, useAppDispatch, useAppSelector, type LiveNotice, type Place } from "./store";
import { STATUS_MS } from "./work";

const PAGES: { place: Place; label: string }[] = [
  { place: "work", label: "Work" },
  { place: "history", label: "History" },
  { place: "settings", label: "Settings" },
];

/** What pages inside Settings read that nothing else does. The slowest take seconds, so they are read once the owner points at Settings. */
const FOR_SETTINGS = ["rules", "voices", "usage"] as const;

/** A notice nobody has acted on yet, on one line. A press opens what it is about, and Close tells June it was put away. Its answers, such as Done or Start recording, are on the bar's card. */
function NewNotice({ notice }: { notice: LiveNotice }) {
  const dispatch = useAppDispatch();
  const [actOnNotice] = useActOnNoticeMutation();
  // A question's notice goes when the daemon stops waiting for its answer, as the bar's card does.
  useEffect(() => {
    const at = Date.parse(notice.expires ?? "");
    if (Number.isNaN(at)) return;
    const timer = setTimeout(() => dispatch(ui.liveNoticeSet(undefined)), Math.max(0, at - Date.now()));
    return () => clearTimeout(timer);
  }, [notice.expires, dispatch]);
  const target = parseTarget(notice);
  const words = [notice.title, notice.body].filter(Boolean).join(": ");
  return (
    <div role="group" aria-label="Notice from June" className="flex min-w-0 items-center gap-1 text-ui text-muted-foreground">
      {target ? (
        <button
          type="button"
          title={words}
          className="min-w-0 truncate rounded-sm py-2 outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
          onClick={() => {
            openTarget(dispatch, target);
            dispatch(ui.liveNoticeSet(undefined));
            // The daemon counts whether a call's card was opened.
            if (notice.kind === "card") void actOnNotice({ ...notice, action: "open" });
          }}
        >
          {words}
        </button>
      ) : (
        <p className="min-w-0 truncate" title={words}>
          {words}
        </p>
      )}
      <Button variant="ghost" size="sm" className="shrink-0 font-normal" aria-label={`Close: ${notice.title}`} onClick={() => {
          dispatch(ui.liveNoticeSet(undefined));
          closeNotice(notice);
          void actOnNotice({ ...notice, action: "dismissed" });
        }}
      >
        Close
      </Button>
    </div>
  );
}

/** The line in the middle of the row: what just went wrong or was done, for a few seconds, and then the newest notice again. */
function Said() {
  const dispatch = useAppDispatch();
  const notice = useAppSelector((s) => s.ui.notice);
  useEffect(() => {
    if (!notice) return;
    const gone = setTimeout(() => dispatch(ui.noticed(undefined)), STATUS_MS);
    return () => clearTimeout(gone);
  }, [notice, dispatch]);
  const live = useAppSelector((s) => s.ui.liveNotice);
  if (notice)
    return (
      <p role="status" title={notice.text} className={`line-clamp-2 text-ui ${notice.kind === "error" ? "text-destructive" : "text-muted-foreground"}`}>
        {notice.text}
      </p>
    );
  return live ? <NewNotice key={`${live.kind}-${live.id}`} notice={live} /> : null;
}

/** The row itself, which App puts above whichever page shows. */
export function TopBar() {
  const dispatch = useAppDispatch();
  const place = useAppSelector((s) => s.ui.place);
  const { isError } = useConversationsQuery();
  const { paused, until } = usePaused();
  const june = useJuneState(!isError, paused);
  return (
    <header className="flex h-14 shrink-0 items-center gap-6 px-8">
      <nav aria-label="Pages" className="flex gap-6">
        {PAGES.map((p) => (
          <button
            key={p.place}
            type="button"
            aria-current={place === p.place ? "page" : undefined}
            onPointerEnter={p.place === "settings" ? () => FOR_SETTINGS.forEach((q) => dispatch(juneApi.util.prefetch(q, undefined, {}))) : undefined}
            onClick={() => dispatch(ui.placeShown(p.place))}
            data-label={p.label}
            // Its bold form, unseen, holds the width, so no word moves when another page is opened.
            className="min-h-11 rounded-sm text-read text-muted-foreground outline-none after:invisible after:block after:h-0 after:overflow-hidden after:font-semibold after:content-[attr(data-label)] hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring aria-[current=page]:font-semibold aria-[current=page]:text-foreground"
          >
            {p.label}
          </button>
        ))}
      </nav>
      <div className="flex min-w-0 flex-1 justify-center">
        <Said />
      </div>
      <PauseControl june={june} up={!isError} paused={paused} until={until} />
    </header>
  );
}
