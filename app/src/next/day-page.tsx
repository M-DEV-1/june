/** One day's page: its date, the daemon's own line about the day, what June wrote about it, the work it raised, and the morning brief folded under it. */

import type { DayView } from "./api";
import { keyed, pageHeading } from "./format";
import { Raised } from "./day-raised";

/** Something June said about the day at another time, folded away. Input: its name and its words. Output: the row, or nothing without words. */
function Folded({ title, text = "" }: { title: string; text?: string }) {
  if (!text.trim()) return null;
  return (
    <details className="group border-b">
      <summary className="flex min-h-14 cursor-pointer list-none items-center justify-between rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring [&::-webkit-details-marker]:hidden">
        {title}
        <span className="text-ui text-muted-foreground">
          <span className="group-open:hidden">Open ›</span>
          <span className="hidden group-open:inline">Close</span>
        </span>
      </summary>
      <p className="pb-4 whitespace-pre-line">{text.trim()}</p>
    </details>
  );
}

/** The page of one day. Input: what the daemon sent. Output: the document. */
export function Page({ page }: { page: DayView }) {
  const heading = (page.heading ?? "").trim();
  const paragraphs = (page.page ?? "").split(/\n+/).map((s) => s.trim()).filter(Boolean);
  return (
    <>
      <h1 className="text-title">{pageHeading(page.date)}</h1>
      {heading ? <p className="mt-1 text-ui text-muted-foreground">{heading}</p> : null}
      <div className="document mt-6">
        {paragraphs.length ? (
          keyed(paragraphs, (s) => s).map(({ key, item }, at) => (
            <p key={key} className={at === 0 ? "text-lead" : undefined}>
              {item}
            </p>
          ))
        ) : (
          <p className="text-muted-foreground">June wrote nothing for this day.</p>
        )}
      </div>
      <Raised title="Raised that day" tasks={page.tasks} />
      <div className={page.tasks?.length ? "" : "mt-8 border-t"}>
        <Folded title="The morning brief" text={page.brief} />
        <Folded title="The evening close" text={page.close === page.page ? "" : page.close} />
      </div>
    </>
  );
}
