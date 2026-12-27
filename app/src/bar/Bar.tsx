/** The one surface June's bar is drawn on. It grows and shrinks with what is laid out on it, and hears the pointer and the keys. */

import { useEffect, useLayoutEffect, useRef, useState, type SyntheticEvent } from "react";
import { shallowEqual, useStore } from "react-redux";

import { DEAF_MS } from "../box";
import { dictationKey } from "../dictate";
import { createSurface } from "../surface";
import { still, useHover, useRun } from "./hooks";
import { Line } from "./Line";
import { Asks, Sheet } from "./Sheet";
import { blurred, escape, released } from "./events";
import { desk } from "./june";
import { selectAway, selectLine } from "./shown";
import { h, type Hover } from "./store";
import { dictate, endDictation, toggleVoice } from "./talking";

/** How long the bar stays as tall as it was under the pointer after a press, in milliseconds. */
const TALL_MS = 1200;

/** Clears a field as if by hand, so Ctrl+Z brings the words back. Output: false where the page cannot do that. */
const clear = (field: HTMLTextAreaElement): boolean => (field.select(), document.execCommand?.("delete") === true);

/** The keys that are heard wherever the focus is: Shift+Space talks, Space on an empty line for June dictates, Escape goes one step back. */
function useKeys() {
  const run = useRun();
  const { getState } = useStore<Hover>();
  useEffect(() => {
    // Heard first, since the hotkey can bring the window up and the next key land before the line has the focus.
    const heard = (e: KeyboardEvent) => {
      const on = e.target as HTMLElement;
      if (e.key === "Escape" && !getState().view.dictating) {
        e.preventDefault();
        const field = on.closest?.<HTMLTextAreaElement>("#line textarea");
        return void ((field?.value && clear(field)) || run(escape()));
      }
      // A key typed into a reply belongs to it.
      if (on.matches?.("#more textarea")) return;
      if (e.code === "Space" && e.shiftKey) return void (e.preventDefault(), run(toggleVoice()));
      const { view, to, dictateStopping } = getState();
      // A button is pressed with Space, and a space in an answer to somebody is typed.
      if (on.closest?.("button, summary") || to) return;
      const act = dictationKey(e, view.input.trim() === "", !!view.dictating, dictateStopping);
      if (!act) return;
      e.preventDefault();
      e.stopPropagation();
      void run(act === "start" ? dictate() : endDictation());
    };
    document.addEventListener("keydown", heard, true);
    return () => document.removeEventListener("keydown", heard, true);
  }, [run, getState]);
}

/** How soon after a right click on a text field its menu has taken the keyboard, in milliseconds. */
const MENU_MS = 300;

/** Follows the main mouse button. A press can end without its release being told here, so everything that shows it is over ends it. Output: where the pointer was last seen. */
function usePress(over: (at?: { clientX: number; clientY: number }) => boolean) {
  const run = useRun();
  const { getState } = useStore<Hover>();
  const seen = useRef<{ clientX: number; clientY: number }>(undefined);
  useEffect(() => {
    const stop = new AbortController();
    // When a text field's menu came up. It takes the keyboard at once and gives it back however it is closed, so that is no leaving.
    let menu = -Infinity;
    const on = <K extends keyof WindowEventMap>(type: K, heard: (e: WindowEventMap[K]) => void) => window.addEventListener(type, heard, { capture: true, signal: stop.signal });
    // What came during the press shows once its click has been handled.
    const end = (e?: Partial<MouseEvent>) => {
      const at = typeof e?.clientX === "number" ? { clientX: e.clientX, clientY: e.clientY! } : seen.current;
      setTimeout(() => run(released(over(at))));
    };
    on("pointerdown", (e) => void ((seen.current = e), e.button === 0 && run(h.pressed())));
    on("pointerup", (e) => void (e.button === 0 && end(e)));
    on("pointermove", (e) => void ((seen.current = e), e.buttons === 0 && end(e)));
    on("pointercancel", end);
    // Without capture only the window's own blur is heard, and none of a field's.
    window.addEventListener("blur", () => Date.now() - menu < MENU_MS || run(blurred()), { signal: stop.signal });
    // A keyboard that comes after the bar has closed is given back.
    window.addEventListener("focus", () => getState().open || desk.release(), { signal: stop.signal });
    // Dragging words already selected would become the system's own drag, which ends the press without saying so.
    on("dragstart", (e) => e.preventDefault());
    // A right click brings the browser's own menu only on a text field.
    on("contextmenu", (e) => ((e.target as HTMLElement).closest?.("textarea") ? (menu = Date.now()) : e.preventDefault(), end(e)));
    return () => stop.abort();
  }, [run, over, getState]);
  return seen;
}

/** Lets no press through for a moment after a press has put something else on the surface, so a second click does nothing to what has come up under it. Input: what is on the surface, and who is told when the moment is over. Output: whether that moment is now, and what the surface hears presses with. */
function useSettling(what: string, over: () => void) {
  const now = useRef({ what, pressed: 0, until: 0, early: false });
  const [, drawAgain] = useState(0);
  const s = now.current;
  if (s.what !== what) {
    if (Date.now() - s.pressed < DEAF_MS) s.until = Date.now() + DEAF_MS;
    s.what = what;
  }
  const { until } = s;
  const settling = Date.now() < until;
  useEffect(() => {
    if (!settling) return;
    const timer = setTimeout(() => drawAgain(until), until - Date.now());
    return () => clearTimeout(timer);
  }, [settling, until]);
  useLayoutEffect(() => {
    if (!settling) over();
  }, [settling, over]);
  /** A press that began too early does nothing either when it ends. */
  const hear = (e: SyntheticEvent, early: boolean) => {
    if (early) (e.preventDefault(), e.stopPropagation());
    else s.pressed = Date.now();
    s.early = early && e.type === "pointerdown";
  };
  return {
    settling,
    onPointerDownCapture: (e: SyntheticEvent) => hear(e, Date.now() < s.until),
    onClickCapture: (e: SyntheticEvent) => hear(e, (s.early && (e.nativeEvent as UIEvent).detail > 0) || Date.now() < s.until),
  };
}

export function Bar({ onSize }: { onSize: () => void }) {
  const run = useRun();
  const surface = useRef<HTMLDivElement>(null);
  const sheet = useRef<HTMLDivElement>(null);
  const { open, grown, away, what, calling } = useHover((s) => ({ open: s.open, grown: s.grown, away: selectAway(s), what: s.open ? "open" : (s.grown?.id ?? selectLine(s).id), calling: s.calling > 0 && !s.view.voice }), shallowEqual);
  const [tall, setTall] = useState(0);
  const { settling, onPointerDownCapture, onClickCapture } = useSettling(what, onSize);
  const { getState } = useStore<Hover>();
  const inside = useRef((at?: { clientX: number; clientY: number }) => {
    const r = surface.current?.getBoundingClientRect();
    return !!at && !!r && at.clientX >= r.left && at.clientX <= r.right && at.clientY >= r.top && at.clientY <= r.bottom;
  });
  useKeys();
  const seen = usePress(inside.current);
  // A surface that shrinks from under a still pointer is told of no leaving, so each new size is held against where the pointer is.
  useEffect(() => createSurface(surface.current!, sheet.current!, still, () => {
    onSize();
    if (getState().over && !getState().leftPressing && seen.current && !inside.current(seen.current)) run(h.left());
  }), [onSize, run, getState, seen]);
  // Under a surface that grows, WebKit tells of a pointer where it last saw one, which may have left since. So an arrival counts once the desktop says so too. Each move asks again until then, one question at a time, and a leaving makes the answer worthless.
  const leavings = useRef(0);
  const asking = useRef(false);
  const moved = useRef(false);
  const arrive = async () => {
    moved.current = true;
    if (asking.current) return;
    asking.current = true;
    while (moved.current && !getState().over) {
      moved.current = false;
      const before = leavings.current;
      if ((await desk.over().catch(() => undefined)) !== false && before === leavings.current) run(h.entered());
    }
    asking.current = false;
  };
  useEffect(() => {
    if (!tall) return;
    const timer = setTimeout(() => setTall(0), TALL_MS);
    return () => clearTimeout(timer);
  }, [tall]);
  return (
    <div
      id="surface"
      ref={surface}
      data-open={open}
      data-settling={settling || undefined}
      hidden={away}
      onPointerEnter={arrive}
      onPointerMove={arrive}
      onPointerLeave={() => (leavings.current++, setTall(0), run(h.left()))}
      // The mouse never gives a button the keyboard, so a space typed after a press cannot press what has come up in its place.
      onMouseDown={(e) => (e.target as HTMLElement).closest("button, summary") && e.preventDefault()}
      onKeyDown={(e) => {
        // Tab goes from the last button back to the line.
        const stops = [...e.currentTarget.querySelectorAll<HTMLElement>("textarea, summary, button:not([tabindex='-1'])")];
        const [first, last] = e.shiftKey ? [stops[stops.length - 1], stops[0]] : [stops[0], stops[stops.length - 1]];
        if (e.key === "Tab" && document.activeElement === last) (e.preventDefault(), first.focus());
      }}
      // While a press changes what is on the bar it keeps its height under the pointer.
      onPointerDownCapture={onPointerDownCapture}
      onClickCapture={(e) => (onClickCapture(e), open && setTall(e.clientY - e.currentTarget.getBoundingClientRect().top + 22))}
    >
      <div id="sheet" ref={sheet} className={open ? "wide" : ""} style={{ minHeight: open && tall ? tall : undefined }}>
        {grown ? <Asks key={grown.id} asked={grown} /> : <Line />}
        {open && !calling && <Sheet />}
      </div>
    </div>
  );
}
