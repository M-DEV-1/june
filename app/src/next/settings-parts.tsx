/** The page, heading and row every Settings page is built from. */

import { useEffect, type ReactNode } from "react";

import { Scroller } from "./parts";

/** One Settings page. Input: the title, the way back to the first page when it is not the first, and what sits at its foot. Escape goes back too, unless a menu or dialog took the press. */
export function Page({ title, onBack, foot, children }: { title: string; onBack?: () => void; foot?: ReactNode; children: ReactNode }) {
  useEffect(() => {
    if (!onBack) return;
    // On the body, so a menu closing on Escape has already claimed the press and the window's own Escape never hears it.
    const escape = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.stopPropagation();
      if (e.defaultPrevented) return;
      e.preventDefault();
      onBack();
    };
    document.body.addEventListener("keydown", escape);
    return () => document.body.removeEventListener("keydown", escape);
  }, [onBack]);

  return (
    <div data-pane className="flex h-full min-h-0 flex-col">
      <Scroller bodyClassName="pt-8 pb-14">
        <div className="mx-auto w-full max-w-[680px] px-8">
          {onBack ? (
            <button type="button" onClick={onBack} className="rounded-sm py-1 text-read text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring">
              ‹ Settings
            </button>
          ) : null}
          <h1 className={`text-figure font-semibold ${onBack ? "mb-5" : "mb-2"}`}>{title}</h1>
          {children}
        </div>
      </Scroller>
      {foot ? <div className="mx-auto w-full max-w-[680px] shrink-0 px-8 pb-5">{foot}</div> : null}
    </div>
  );
}

/** The name over a group of rows, with how many there are when that is worth saying. */
export function Heading({ children, count }: { children: ReactNode; count?: number }) {
  return (
    <h2 className="mt-8 mb-1 flex gap-2 text-read font-semibold">
      {children}
      {count === undefined ? null : <span className="font-normal text-muted-foreground">{count}</span>}
    </h2>
  );
}

/** One row: what it is, a line under it when there is one, and its control or value on the right. */
export function Line({ id, label, hint, children }: { id?: string; label: string; hint?: ReactNode; children?: ReactNode }) {
  return (
    <div id={id} className="flex min-h-14 flex-wrap items-center justify-between gap-x-6 gap-y-1 border-t py-2 first:border-t-0">
      <div className="min-w-0">
        <div className="text-read">{label}</div>
        {hint ? <div className="text-ui text-muted-foreground">{hint}</div> : null}
      </div>
      {children}
    </div>
  );
}
