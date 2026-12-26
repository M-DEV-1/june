/** The picture behind the Work page: the owner's day as one field of dots that fills the window, with the hour now moving in it and the dots under the pointer answering it. */

import { useEffect, useRef } from "react";

import type { DaySpan } from "./api";

/** How far apart the dots are in pixels, and the hour the day starts at when nothing was seen earlier. */
const [PITCH, FIRST_HOUR] = [14, 6];
/** How often the field is drawn while the pointer or the page moved lately and after that, and how long lately is, in milliseconds. */
const [MOVING_MS, RESTING_MS, STILL_AFTER_MS] = [83, 500, 20_000];
/** How many dots wide the ring around the hour now grows, and how many dots around the pointer light up. */
const [RING, REACH] = [10, 5];

/** What one column of dots stands for: how tall its stretch of the day is in dots, which goal it was for, and when it starts. */
type Col = { tall: number; goal: number; at: number };

/** Draws the day. Input: the stretches of the day, the name of each goal, the times something began to wait for the owner, the goal that is open, and what to do when a goal's stretch is pressed. Output: a canvas that fills its parent and a small line of words that follows the pointer. */
export function DayField({ day, names, waits, open, onPick, className = "" }: { day: DaySpan[]; names: string[]; waits: string[]; open?: number; onPick: (goal: number) => void; className?: string }) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const words = useRef<HTMLParagraphElement>(null);
  const live = useRef({ day, names, waits, open, onPick });
  live.current = { day, names, waits, open, onPick };
  const key = JSON.stringify([day, waits, open]);
  useEffect(() => {
    const cv = canvas.current!;
    const still = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    const back = document.createElement("canvas");
    let [cols, rows, mid, nowCol, theme] = [0, 0, 0, 0, ""];
    let line: Col[] = [];
    let ink: Record<string, string> = {};
    let point: { c: number; r: number } | undefined;
    /** Whether a pointer event is over the field itself and not over the page's words or something that can be pressed. */
    const free = (e: Event) => !(e.target as Element).closest?.("button, a, input, textarea, summary, article, h1, p, [role=dialog]");
    const dot = (g: CanvasRenderingContext2D, c: number, r: number, a: number, q: string, size = 0.34) => {
      if (a <= 0) return;
      g.fillStyle = `rgba(${ink[q]},${Math.min(1, a)})`;
      g.beginPath();
      g.arc((c + 0.5) * PITCH, (r + 0.5) * PITCH, PITCH * size, 0, 7);
      g.fill();
    };
    /** Works out the columns from the day and draws everything that does not move onto a canvas kept aside. */
    const build = () => {
      const box = cv.parentElement!.getBoundingClientRect();
      const k = devicePixelRatio || 1;
      [cols, rows] = [Math.floor(box.width / PITCH), Math.floor(box.height / PITCH)];
      if (cols < 4 || rows < 4) return;
      for (const c of [cv, back]) [c.width, c.height] = [cols * PITCH * k, rows * PITCH * k];
      cv.style.width = `${cols * PITCH}px`;
      cv.style.height = `${rows * PITCH}px`;
      theme = document.documentElement.dataset.theme ?? "";
      const style = getComputedStyle(document.documentElement);
      ink = Object.fromEntries(["v", "a", "dot"].map((q) => [q, style.getPropertyValue(`--px-${q}`)]));
      const { day, waits } = live.current;
      const now = Date.now();
      const first = new Date(now);
      first.setHours(Math.min(FIRST_HOUR, ...day.map((s) => new Date(s.at).getHours())), 0, 0, 0);
      const last = new Date(now).setHours(24, 0, 0, 0);
      const each = (last - first.getTime()) / cols;
      const colOf = (at: number) => Math.floor((at - first.getTime()) / each);
      mid = Math.round(rows * 0.72);
      nowCol = colOf(now);
      // Each column takes the busiest stretch that crosses it, and its height is how much was seen in it against the busiest of the day.
      const most = Math.max(1, ...day.map((s) => s.seen / s.mins));
      const reach = Math.max(3, Math.round(rows * 0.12));
      line = Array.from({ length: cols }, (_, c) => ({ tall: 0, goal: -1, at: first.getTime() + c * each }));
      for (const s of day) {
        const from = Date.parse(s.at);
        for (let c = Math.max(0, colOf(from)); c <= Math.min(cols - 1, colOf(from + s.mins * 60_000 - 1)); c++) {
          const tall = Math.max(1, Math.round((s.seen / s.mins / most) ** 0.7 * reach));
          if (tall > line[c].tall) line[c] = { ...line[c], tall, goal: s.goal };
        }
      }
      // Each height leans on its neighbours, so the day reads as one shape and not as bars.
      const raw = line.map((l) => l.tall);
      line.forEach((l, c) => l.tall > 0 && (l.tall = Math.max(1, Math.round(((raw[c - 1] ?? raw[c]) + 2 * raw[c] + (raw[c + 1] ?? raw[c])) / 4))));
      const g = back.getContext("2d");
      if (!g) return void (cols = 0);
      g.setTransform(k, 0, 0, k, 0, 0);
      g.clearRect(0, 0, cols * PITCH, rows * PITCH);
      for (let c = 0; c < cols; c++)
        for (let r = 0; r < rows; r++) {
          const [d, { tall }] = [Math.abs(r - mid), line[c]];
          if (tall > 0 && d <= tall) dot(g, c, r, 0.34 + 0.5 * (1 - d / (tall + 1)) ** 1.5, "v");
          else if (d === 0) dot(g, c, r, c <= nowCol ? 0.34 : 0.2, "dot");
          // The rest of the window thins out away from the day's line, so the page's words sit on quiet ground.
          else dot(g, c, r, 0.035 + 0.075 * Math.max(0, 1 - d / (rows * 0.55)) ** 2, "dot", 0.26);
        }
      // Something that began to wait for the owner stands over its moment in amber.
      for (const at of waits) {
        const c = Math.min(cols - 1, Math.max(0, colOf(Date.parse(at))));
        const top = mid - line[c].tall - 3;
        for (const [x, y, a] of [[0, 0, 1], [-1, 0, 0.5], [1, 0, 0.5], [0, -1, 0.5], [0, 1, 0.5]]) dot(g, c + x, top + y, a, "a");
      }
      // The hours are named under the line, one in every three.
      g.font = "11px 'Geist Variable', system-ui, sans-serif";
      g.textAlign = "center";
      g.fillStyle = `rgba(${ink.dot},0.5)`;
      for (let h = new Date(first); h.getTime() < last; h.setHours(h.getHours() + 3)) {
        const c = colOf(h.getTime());
        if (c > 1 && c < cols - 2) g.fillText(h.toLocaleTimeString([], { hour: "numeric" }), (c + 0.5) * PITCH, (mid + reach + 1.9) * PITCH);
      }
    };
    /** Draws one frame: the kept picture, then the few dots that move. */
    const draw = () => {
      if (document.hidden) return;
      if (theme !== (document.documentElement.dataset.theme ?? "") || Math.floor(cv.parentElement!.clientWidth / PITCH) !== cols || Math.floor(cv.parentElement!.clientHeight / PITCH) !== rows) build();
      const g = cv.getContext("2d");
      if (!g || cols < 4) return;
      const k = devicePixelRatio || 1;
      g.setTransform(1, 0, 0, 1, 0, 0);
      g.clearRect(0, 0, cv.width, cv.height);
      g.drawImage(back, 0, 0);
      g.setTransform(k, 0, 0, k, 0, 0);
      const t = still ? 1.3 : Date.now() / 1000;
      // A ring grows out of the hour now, and the column of now stands lit.
      const phase = (t * 2.2) % (RING + 3);
      for (let c = nowCol - RING; c <= nowCol + RING; c++)
        for (let r = mid - RING; r <= mid + RING; r++) {
          const d = Math.hypot(c - nowCol, r - mid);
          if (c >= 0 && c < cols && r >= 0 && r < rows && d <= RING) dot(g, c, r, Math.max(0, 1 - Math.abs(d - phase) * 0.8) * (1 - d / (RING + 1)) * 0.9 + (c === nowCol ? 0.4 * (1 - d / RING) ** 2 : 0), "v", 0.36);
        }
      // The goal under the pointer, or the one that is open, lights up everywhere it was worked on.
      const lit = point && line[point.c]?.goal >= 0 && Math.abs(point.r - mid) <= line[point.c].tall + 2 ? line[point.c].goal : (live.current.open ?? -1);
      if (lit >= 0) for (let c = 0; c < cols; c++) if (line[c].goal === lit) for (let r = mid - line[c].tall; r <= mid + line[c].tall; r++) dot(g, c, r, 0.55, "v", 0.4);
      if (point)
        for (let c = point.c - REACH; c <= point.c + REACH; c++)
          for (let r = point.r - REACH; r <= point.r + REACH; r++) {
            const d = Math.hypot(c - point.c, r - point.r);
            if (c >= 0 && c < cols && r >= 0 && r < rows && d <= REACH) dot(g, c, r, 0.3 * (1 - d / REACH) ** 1.5, Math.abs(r - mid) <= line[c].tall && line[c].tall ? "v" : "dot", 0.3 + 0.14 * (1 - d / REACH));
          }
    };
    let timer: ReturnType<typeof setTimeout> | undefined;
    let woke = Date.now();
    const tick = () => {
      draw();
      timer = still || document.hidden ? undefined : setTimeout(tick, Date.now() - woke > STILL_AFTER_MS ? RESTING_MS : MOVING_MS);
    };
    const wake = () => {
      woke = Date.now();
      if (timer === undefined) still ? draw() : tick();
    };
    /** Says the time under the pointer and what was worked on then, beside the pointer. */
    const move = (e: PointerEvent) => {
      const box = cv.getBoundingClientRect();
      const [c, r] = [Math.floor((e.clientX - box.left) / PITCH), Math.floor((e.clientY - box.top) / PITCH)];
      const inside = c >= 0 && c < cols && r >= 0 && r < rows && free(e);
      point = inside ? { c, r } : undefined;
      const said = words.current;
      if (said) {
        const col = line[c];
        const near = inside && Math.abs(r - mid) <= Math.max(3, col.tall + 2);
        said.style.opacity = near ? "1" : "0";
        if (near) {
          const name = col.goal >= 0 ? live.current.names[col.goal] : "";
          said.textContent = [new Date(col.at).toLocaleTimeString([], { hour: "numeric", minute: "2-digit" }), name].filter(Boolean).join(" · ");
          said.style.transform = `translate(${Math.min(box.width - 260, Math.max(8, e.clientX - box.left + 14))}px, ${e.clientY - box.top - 34}px)`;
        }
      }
      wake();
      if (still) draw();
    };
    const press = (e: MouseEvent) => {
      const goal = point && free(e) && Math.abs(point.r - mid) <= line[point.c].tall + 2 ? line[point.c].goal : -1;
      if (goal >= 0) live.current.onPick(goal);
    };
    build();
    tick();
    const signs = ["keydown", "visibilitychange"];
    for (const sign of signs) document.addEventListener(sign, wake);
    document.addEventListener("pointermove", move);
    document.addEventListener("click", press);
    const sized = typeof ResizeObserver === "function" ? new ResizeObserver(wake) : undefined;
    sized?.observe(cv.parentElement!);
    return () => {
      clearTimeout(timer);
      sized?.disconnect();
      for (const sign of signs) document.removeEventListener(sign, wake);
      document.removeEventListener("pointermove", move);
      document.removeEventListener("click", press);
    };
  }, [key]);
  return (
    <div aria-hidden="true" className={`absolute inset-0 overflow-hidden transition-opacity duration-500 ${className}`}>
      <canvas ref={canvas} />
      <p ref={words} className="pointer-events-none absolute top-0 left-0 max-w-[250px] truncate rounded-md bg-background/90 px-2 py-1 text-base text-foreground opacity-0 shadow-sm transition-opacity duration-150" />
    </div>
  );
}
