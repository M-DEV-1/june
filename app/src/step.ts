/** A step June can take on an item when the owner presses it. The hover box and the main page both decide what a press does here, so the two never differ. */

/** The step as the daemon gives it: its kind, the label on its button, the goal June is given, and the item's project folder for a coding job. Mirrors work.Offer. */
export type Offer = { kind: string; label: string; goal: string; dir: string };

/** How one surface carries a step out: start a coding job, ask June with the item under the question and give back her text, or open the item's session. */
export type StepHands = {
  job: (goal: string, dir: string) => Promise<boolean>;
  ask: (goal: string, item: string) => Promise<string | undefined>;
  open: (item: string) => Promise<boolean>;
};

/** How a step ended: whether it worked, and the text to read or send when it made one. */
export type StepEnd = { ok: boolean; text?: string };

/** The steps begun in this window, by item and step, so two presses start one and a page written anew does not offer it again. */
const begun = new Map<string, Promise<StepEnd>>();
const key = (offer: Offer, item: string) => [item, offer.kind, offer.goal].join("\n");

/** Whether this step was pressed here and is in work or finished. A failed one is not. */
export const stepBegun = (offer: Offer, item: string) => begun.has(key(offer, item));

/** What a press on a step does, by its kind. Input: the step, its item's id and the surface's ways of doing things. Output: undefined for a kind this build does not know, which means no button; otherwise the function to call on a press, which starts the step once however often it is called and says how it ended. A step that failed can be pressed again. */
export function stepPress(offer: Offer, item: string, hands: StepHands): (() => Promise<StepEnd>) | undefined {
  const kinds: Record<string, () => Promise<StepEnd>> = {
    job: () => hands.job(offer.goal, offer.dir).then((ok) => ({ ok })),
    ask: () => hands.ask(offer.goal, item).then((text) => ({ ok: text !== undefined, text })),
    open: () => hands.open(item).then((ok) => ({ ok })),
  };
  if (!Object.hasOwn(kinds, offer.kind)) return undefined;
  const k = key(offer, item);
  return () => {
    const running = begun.get(k) ?? kinds[offer.kind]().catch((): StepEnd => ({ ok: false }));
    begun.set(k, running);
    void running.then((end) => end.ok || begun.delete(k));
    return running;
  };
}
