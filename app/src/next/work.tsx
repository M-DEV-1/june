/** The Work page, what the window opens on: what needs the owner, what is moving, what is done and what has not started. It reads GET /work, which the daemon's "work" event marks stale. */

import { useState } from "react";

import { Button } from "@/components/ui/button";
import { useMarkWorkMutation, useWorkQuery, type WorkItem } from "./api";
import { workSections } from "./format";
import { Blank, HEAD, PageHeader, Scroller, SectionHeading, TAIL, MEASURE } from "./parts";
import { ui, useAppDispatch } from "./store";
import { NeedsYou, WorkRow, type Mark } from "./work-row";
import { StartJob } from "./work-start";

/** How many rows of a list show before "Show all". */
const FEW = 4;

/** One titled list of rows, the first few of them until asked for the rest. Nothing is drawn for an empty one. */
function Section({ title, items, mark, more, onAll }: { title: string; items: WorkItem[]; mark: Mark; more?: boolean; onAll?: () => void }) {
  const [all, setAll] = useState(false);
  const hidden = more || (!all && items.length > FEW);
  if (items.length === 0 && !more) return null;
  return (
    <section aria-label={title}>
      <SectionHeading aside={items.length}>{title}</SectionHeading>
      <ul className="-mx-3 flex flex-col">
        {(all ? items : items.slice(0, FEW)).map((i) => (
          <WorkRow key={i.id} item={i} mark={mark} />
        ))}
      </ul>
      {hidden ? (
        <Button
          variant="ghost"
          className="mt-1 -ml-2.5 h-8 text-muted-foreground"
          onClick={() => {
            setAll(true);
            onAll?.();
          }}
        >
          Show all
        </Button>
      ) : null}
    </section>
  );
}

export function WorkScreen() {
  const dispatch = useAppDispatch();
  const { data: items, isError } = useWorkQuery();
  const [markWork] = useMarkWorkMutation();
  const [marked, setMarked] = useState<{ item: WorkItem; mark: "done" | "hidden" }>();
  const [allDone, setAllDone] = useState(false);
  const now = new Date();

  const send = (id: string, mark: "done" | "hidden" | "") =>
    markWork({ id, mark })
      .unwrap()
      .then(() => true)
      .catch(() => {
        dispatch(ui.noticed({ text: "Could not change that item", kind: "error" }));
        return false;
      });
  const mark: Mark = (item, m) => void send(item.id, m).then((ok) => ok && setMarked({ item, mark: m }));

  const lists = workSections(items ?? [], now, allDone);
  const asks = lists.needs_you.length;
  const olderDone = (items ?? []).filter((i) => i.state === "done").length > lists.done.length;
  // A failed re-read keeps the old rows in the cache, so a lost daemon is said instead of showing them as current.
  const down = isError;

  return (
    <div data-pane className="flex h-full min-h-0 flex-col">
      <PageHeader>
        <span className="text-ui font-medium max-[860px]:pl-6">Work</span>
      </PageHeader>
      <Scroller bodyClassName={`${HEAD} ${TAIL}`}>
        <div className={`${MEASURE} flex flex-col gap-12`}>
          {!items || down ? (
            <Blank up={!down} loading={!items && !down} empty="Looking…" />
          ) : (
            <>
              <section aria-label="Needs you">
                <h1 className="text-figure text-foreground">{asks === 0 ? "Nothing needs you" : asks === 1 ? "1 thing needs you" : `${asks} things need you`}</h1>
                {asks === 0 ? (
                  <p className="mt-2 text-read text-muted-foreground">{lists.in_progress.some((i) => i.running) ? "Work is moving. Questions will show up here." : "Questions from your sessions and jobs will show up here."}</p>
                ) : (
                  <ul className="mt-6 flex flex-col divide-y divide-hairline">
                    {lists.needs_you.map((i) => (
                      <NeedsYou key={i.id} item={i} mark={mark} />
                    ))}
                  </ul>
                )}
              </section>
              <StartJob items={items} />
              <Section title="In progress" items={lists.in_progress} mark={mark} />
              <Section title={allDone ? "Done this week" : "Done today"} items={lists.done} mark={mark} more={olderDone} onAll={() => setAllDone(true)} />
              <Section title="Not started" items={lists.not_started} mark={mark} />
            </>
          )}
        </div>
      </Scroller>
      <div role="status" className="pointer-events-none absolute inset-x-0 bottom-4 flex justify-center">
        {marked ? (
          <div className="pointer-events-auto flex max-w-[90%] items-center gap-2 rounded-lg bg-popover py-1 pr-1 pl-4 shadow-md">
            <span className="truncate text-ui" title={marked.item.title}>
              {marked.mark === "done" ? "Marked done" : "Hidden"}: {marked.item.title}
            </span>
            <Button variant="ghost" className="h-8" onClick={() => void send(marked.item.id, "").then((ok) => ok && setMarked(undefined))}>
              Undo
            </Button>
          </div>
        ) : null}
      </div>
    </div>
  );
}
