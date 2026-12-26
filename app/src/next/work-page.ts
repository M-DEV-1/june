/** What the Work page says, worked out from what June wrote and from what is true now. Data in, sentences and lists out. */

import type { PagePart, WorkItem, WorkPage } from "./api";

/** Every way an item can stand, in the order a person needs them, with the words for that many items. */
const STANDS: [is: (i: WorkItem) => boolean, say: (n: number) => string][] = [
  [(i) => i.state === "needs_you", (n) => (n === 1 ? "1 question for you" : `${n} questions for you`)],
  [(i) => i.state === "in_progress" && !!i.running, (n) => `${n} running now`],
  [(i) => i.state === "done", (n) => `${n} finished`],
  [(i) => i.state === "in_progress" && !i.running, (n) => `${n} paused`],
  [(i) => i.state === "not_started", (n) => `${n} not started`],
  [(i) => i.state === "set_aside", (n) => `${n} set aside`],
];

/** What has to stay the same about each item for a sentence about it to stay true, by id. */
export type Standings = Record<string, string>;
const standing = (i: WorkItem) => `${STANDS.findIndex(([is]) => is(i))} ${i.question ?? ""}`;
export const standings = (items: WorkItem[]): Standings => Object.fromEntries(items.map((i) => [i.id, standing(i)]));

/** A sentence of the page with the items it is about, as they are now, and when June wrote it. */
export type Line = Omit<PagePart, "items"> & { items: WorkItem[]; at?: string };

/** One counted line for each way the items stand. */
export const plainLines = (items: WorkItem[]): Line[] => STANDS.map(([is, say]) => ({ of: items.filter(is), say })).flatMap(({ of, say }) => (of.length > 0 ? [{ text: say(of.length), items: of }] : []));

const asked = (i: WorkItem): Line => ({ text: i.question || i.title, items: [i], open: true });

/** Everything the page draws. Input: the items now, the page June wrote if any, how the items stood when that page was first shown, and the question whose answer is half typed. Output: the lead, the lines, the items that changed since they were written about, and the items nothing mentions. An empty lead means the first line takes its place.
 *
 * A sentence about an item that has changed goes, and the lead goes with the first of them. With no page the first question leads, then one line for each state. */
export function compose(all: WorkItem[], page: WorkPage | null, then: Standings, keep = ""): { lead: string; lines: Line[]; moved: WorkItem[]; rest: WorkItem[] } {
  // Jobs that wait for an answer come first, because they are stopped until they get one, and then the newest.
  const items = [...all].sort((a, b) => Number(b.asks ?? false) - Number(a.asks ?? false) || Date.parse(b.last_at) - Date.parse(a.last_at));
  const needs = items.filter((i) => i.state === "needs_you");
  if (!page) {
    const first = needs.find((i) => i.id === keep) ?? needs[0];
    const others = plainLines(items.filter((i) => i !== first));
    if (needs.length > 1) others[0].text = `${needs.length - 1} more ${needs.length === 2 ? "question" : "questions"}`;
    return { lead: first ? plainLines(needs)[0].text : "Nothing needs you", lines: [...(first ? [asked(first)] : []), ...others], moved: [], rest: [] };
  }
  const changed = (i: WorkItem) => (i.id in then && then[i.id] !== standing(i)) || (!i.running && Date.parse(i.last_at) > Date.parse(page.at));
  const written = page.parts.map((p): Line => ({ ...p, at: page.at, items: items.filter((i) => p.items.includes(i.id)) }));
  const holds = (l: Line, n: number) => l.items.length === page.parts[n].items.length && !l.items.some(changed);
  const lines = written.filter(holds);
  const moved = written.filter((l, n) => !holds(l, n)).flatMap((l) => l.items.filter((i) => changed(i) && i.state !== "needs_you"));
  const unsaid = () => items.filter((i) => !moved.includes(i) && !lines.some((l) => l.items.includes(i)));
  lines.push(...unsaid().filter((i) => i.state === "needs_you" && changed(i)).map(asked));
  const leads = lines.length === written.length && !(written[0]?.items ?? items).some(changed);
  if (!leads && lines.length === 0 && needs.length > 0) lines.push(asked(needs[0]));
  return { lead: leads ? page.lead : lines.length > 0 ? "" : "Nothing needs you", lines, moved, rest: unsaid() };
}
