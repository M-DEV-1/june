/** One day as History shows it: what June wrote that night, the work it raised, and a box to ask about it. */

import { useDayQuery, useDaysQuery, type DaySummary } from "./api";
import { Composer } from "./chat-composer";
import { pageHeading } from "./format";
import { Blank, Scroller } from "./parts";
import { useAppSelector } from "./store";
import { Page } from "./day-page";

/** Which day is open. Input: the days and the one picked, if any. Output: its date: the picked one, or the newest with a page. */
export const dayPicked = (days: DaySummary[] = [], date?: string): string | undefined => date ?? (days.find((d) => d.has_page) ?? days[0])?.date;

/** The open day beside the list, and its box across the page's foot. */
export function DayPane() {
  const { data: days, isError, isLoading } = useDaysQuery();
  const date = dayPicked(days, useAppSelector((s) => s.ui.date));
  // currentData rather than data: RTK Query keeps the previous day's page in data while the new one is read.
  const { currentData: page } = useDayQuery(date ?? "", { skip: !date });
  return (
    <>
      <article className="flex min-h-0 w-full max-w-[660px] min-w-0 flex-col text-[16px] leading-[1.6]">
        <Scroller key={date} bodyClassName={page ? "pb-10" : "flex"}>
          {page ? <Page page={page} /> : <Blank up={!isError} loading={isLoading || Boolean(date)} empty="No days written yet." hint="June writes a page for the day each night, from what it saw and heard. The first one appears after the first full day it has been running." />}
        </Scroller>
      </article>
      <Composer draftKey={`day:${date ?? ""}`} fresh placeholder={date ? "Ask about this day" : undefined} context={date && `This is about the user's day of ${pageHeading(date)} (${date}).`} />
    </>
  );
}
