/** The picture behind the Work page: the owner's day as a land of dots that fills the window. Each goal is a hill where it was worked on, the nearest and brightest the one worked on last, and the hour is a sun or moon that travels over them. */

import { useEffect, useRef } from "react";

import type { Day, Stretch } from "./api";
import { isoDay } from "./format";

/** How far apart the dots are in pixels, and the hour the day starts at when nothing was seen earlier. */
const [PITCH, FIRST_HOUR] = [14, 6];
/** How often the picture is drawn while it arrives or the pointer moves, how often the sun is drawn at rest, and how long the hills take to rise when the page opens, in milliseconds. */
const [MOVING_MS, RESTING_MS, ARRIVES_MS] = [83, 1000, 1800];
/** How many dots around the pointer light up, how many dots of light the sun has around it, how many columns apart two lamps stand at least, and how many minutes a stretch is. */
const [REACH, HALO, APART, STRETCH_MIN] = [4, 11, 3, 10];

/** One hill: the goal it is for (-1 for the ground in front, -2 for yesterday far behind), its height in dots at each column, and how near it stands from 0 to 1. */
type Hill = { goal: number; tops: number[]; near: number };

/** A fixed number from 0 to 1 for each dot, the same every time, for the stars. */
const scatter = (c: number, r: number) => (((Math.sin(c * 127.1 + r * 311.7) * 43758.5) % 1) + 1) % 1;

/** Something that waits for the owner: its item, when it began to wait, and its subject in a few words. */
export type Wait = { id: string; at: string; subject: string };

/** Draws the day. Input: today's stretches and an earlier day's, the goals, what waits for the owner and which of those is in front, how many more wait than have a lamp, the goal that is open, whether the page's words need room so the hills stand lower, and what to do when a goal's hill, a waiting thing's lamp or the lamp for the rest is pressed. Output: a canvas that fills its parent, a small one for the sun, a lamp to press for each waiting thing, and a small line of words that follows the pointer. */
export function DayField({ day, goals, waits, more = 0, front, open, low = false, onPick, onFront, onMore, className = "" }: { day: Day[]; goals: { id: string; name: string }[]; waits: Wait[]; more?: number; front?: string; open?: string; low?: boolean; onPick: (goal: string) => void; onFront: (item: string) => void; onMore: () => void; className?: string }) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const sunCanvas = useRef<HTMLCanvasElement>(null);
  const words = useRef<HTMLParagraphElement>(null);
  const lamps = useRef<(HTMLButtonElement | null)[]>([]);
  const live = useRef({ goals, open, low, front, onPick });
  live.current = { goals, open, low, front, onPick };
  const repaint = useRef<() => void>(undefined);
  useEffect(() => repaint.current?.(), [open, low, front]);
  const key = JSON.stringify([day, waits, more, goals.map((g) => g.id)]);
  /** Says a waiting thing's subject beside its lamp. */
  const peek = (n: number, on: boolean) => {
    const [said, lamp] = [words.current, lamps.current[n]];
    if (!said || !lamp) return;
    said.style.opacity = on ? "1" : "0";
    said.textContent = waits[n]?.subject ?? `${more} more wait for you`;
    const [at, box] = [lamp.getBoundingClientRect(), lamp.parentElement!.getBoundingClientRect()];
    said.style.transform = `translate(${Math.min(box.width - 260, Math.max(8, at.left - box.left - 20))}px, ${at.top - box.top - 34}px)`;
  };
  /** Brings the lamp before or after this one to the front, with the left and right arrow keys. */
  const step = (e: React.KeyboardEvent, n: number) => {
    const next = e.key === "ArrowRight" ? n + 1 : e.key === "ArrowLeft" ? n - 1 : -1;
    if (!lamps.current[next]) return;
    e.preventDefault();
    lamps.current[next]?.focus();
    if (waits[next]) onFront(waits[next].id);
  };
  useEffect(() => {
    const cv = canvas.current!;
    const still = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    let [cols, rows, land, nowCol, theme, first, each, far] = [0, 0, 0, 0, "", 0, 1, ""];
    let hills: Hill[] = [];
    let beacons: number[] = [];
    let ink: Record<string, string> = {};
    let sun = { c: 0, r: 0, low: 0, night: false };
    let point: { c: number; r: number } | undefined;
    let [grow, pulse, hover] = [1, 0, -1];
    const born = Date.now();
    /** Whether a pointer event is over the picture itself and not over the page's words or something that can be pressed. */
    const free = (e: Event) => !(e.target as Element).closest?.("button, a, input, textarea, summary, article, h1, p, [role=dialog]");
    /** How high the hill stands at a column while the land is still rising. */
    const top = (h: Hill, c: number) => (h.goal === -1 ? h.tops[c] : land + (h.tops[c] - land) * grow * (live.current.low ? 0.45 : 1));
    /** The nearest hill that covers a dot, and how far under its ridge the dot is. */
    const hillAt = (c: number, r: number): [Hill, number] | undefined => {
      for (let i = hills.length - 1; i >= 0; i--) if (rows - r <= top(hills[i], c)) return [hills[i], top(hills[i], c) - (rows - r)];
    };
    /** Works out the hills, the ground and where the sun stands from the day and the time now. */
    let built = 0;
    const build = () => {
      built = Date.now();
      const box = cv.parentElement!.getBoundingClientRect();
      const k = devicePixelRatio || 1;
      [cols, rows] = [Math.floor(box.width / PITCH), Math.floor(box.height / PITCH)];
      if (cols < 4 || rows < 4 || !cv.getContext("2d")) return void (cols = 0);
      [cv.width, cv.height] = [cols * PITCH * k, rows * PITCH * k];
      cv.style.width = `${cols * PITCH}px`;
      cv.style.height = `${rows * PITCH}px`;
      theme = document.documentElement.dataset.theme ?? "";
      const style = getComputedStyle(document.documentElement);
      ink = Object.fromEntries(["v", "a", "s", "dot"].map((q) => [q, style.getPropertyValue(`--px-${q}`)]));
      const now = new Date();
      const midnight = new Date(now).setHours(0, 0, 0, 0);
      const today = (day.find((d) => d.date === isoDay(now))?.stretches ?? []).map((s) => ({ ...s, n: goals.findIndex((g) => g.id === s.goal) }));
      const before = day.find((d) => d.date < isoDay(now));
      far = before ? new Date(`${before.date}T12:00`).toLocaleDateString([], { weekday: "long" }) : "";
      first = new Date(now).setHours(Math.min(FIRST_HOUR, ...today.map((s) => new Date(s.at).getHours())), 0, 0, 0);
      each = (midnight + 86_400_000 - first) / cols;
      const colOf = (at: number) => Math.floor((at - first) / each);
      nowCol = Math.min(cols - 1, colOf(now.getTime()));
      land = Math.max(4, Math.round(rows * 0.13));
      const [rise, most] = [rows * 0.2, Math.max(1, ...day.flatMap((d) => d.stretches.map((s) => s.seen)))];
      /** How much was seen at each column in some stretches, spread over its neighbours so a block of work becomes a rounded hill. */
      const shape = (spans: Stretch[], shift = 0) => {
        const raw = new Array<number>(cols).fill(0);
        for (const s of spans) for (let c = Math.max(0, colOf(Date.parse(s.at) + shift)); c <= Math.min(cols - 1, colOf(Date.parse(s.at) + shift + STRETCH_MIN * 60_000 - 1)); c++) raw[c] = Math.max(raw[c], s.seen / most);
        return raw.map((_, c) => {
          let [sum, weight] = [0, 0];
          for (let d = -6; d <= 6; d++) if (raw[c + d] !== undefined) [sum, weight] = [sum + raw[c + d] * Math.exp((-d * d) / 9), weight + Math.exp((-d * d) / 9)];
          return sum / weight;
        });
      };
      // The goals in the order they were last worked on, so the latest stands nearest.
      const order = [...new Set(today.map((s) => s.n))].sort((a, b) => Math.max(...today.filter((s) => s.n === a).map((s) => Date.parse(s.at))) - Math.max(...today.filter((s) => s.n === b).map((s) => Date.parse(s.at))));
      const hill = (goal: number, soft: number[], back: number, near: number): Hill => ({ goal, near, tops: soft.map((s, c) => land + rise * s ** 0.8 + (back + 0.7 * Math.sin(c * 0.55 + goal * 2.1) + 0.5 * Math.sin(c * 1.3 + back)) * Math.min(1, s * 5)) });
      hills = order.map((g, n) => hill(g, shape(today.filter((s) => s.n === g)), (order.length - 1 - n) * 1.7, order.length > 1 ? n / (order.length - 1) : 1));
      // Before noon the earlier day's hills stand far behind, faint, at the hours they were worked.
      if (now.getHours() < 12 && before?.stretches.length) hills.unshift(hill(-2, shape(before.stretches, midnight - new Date(`${before.date}T00:00`).getTime()), order.length * 1.7 + 2, 0));
      // The ground in front runs the whole width and is never quite flat.
      hills.push({ goal: -1, near: 1, tops: Array.from({ length: cols }, (_, c) => land - 1 + 0.9 * Math.sin(c * 0.11 + 1) + 0.5 * Math.sin(c * 0.31)) });
      // Each lamp stands at its moment, moved along until every one can be touched on its own, with one more at the end for the rest.
      beacons = [...waits.map((w) => colOf(Date.parse(w.at))), ...(more > 0 ? [cols] : [])];
      beacons.forEach((b, n) => (beacons[n] = Math.max(1, b, (beacons[n - 1] ?? -APART) + APART)));
      for (let n = beacons.length - 1; n >= 0; n--) beacons[n] = Math.min(beacons[n], (beacons[n + 1] ?? cols - 2 + APART) - APART);
      // The sun climbs until early afternoon and is down by eight, and then it is the moon.
      const hour = now.getHours() + now.getMinutes() / 60;
      const night = hour >= 20 || hour < FIRST_HOUR;
      const height = night ? 0.7 : Math.sin((Math.PI * (hour - FIRST_HOUR)) / 14);
      const ridge = Math.max(...hills.map((h) => h.tops[nowCol]));
      sun = { c: nowCol, r: Math.round(rows - ridge - 4 - height * rows * 0.08), low: night ? 0 : 1 - height, night };
      place();
    };
    /** How many dots above the lower edge a waiting thing's lamp stands. */
    const lampAt = (b: number) => Math.round(Math.max(...hills.map((h) => top(h, b))) + 3);
    /** Puts each lamp's button over its dots. */
    const place = () => beacons.forEach((b, n) => lamps.current[n] && (lamps.current[n]!.style.transform = `translate(${(b + 0.5) * PITCH - 16}px, ${(rows - lampAt(b) + 0.5) * PITCH - 16}px)`));
    /** The first and last column where a goal's hill stands above the ground. */
    const span = (goal: number) => {
      const tops = hills.find((h) => h.goal === goal)?.tops ?? [];
      const over = tops.flatMap((t, c) => (t > land + 0.3 ? [c] : []));
      return [over[0] ?? 0, over[over.length - 1] ?? -1];
    };
    /** How bright one dot is, in which colour and how big: the sun or moon and their light, a beacon, a hill, or the sky. */
    const scene = (c: number, r: number): [number, string, number] => {
      const near = point ? Math.max(0, 1 - Math.hypot(c - point.c, r - point.r) / REACH) ** 1.5 : 0;
      const hit = hillAt(c, r);
      if (hit) {
        const [h, under] = hit;
        const light = (sun.night ? 0.62 : 0.72) + (sun.night ? 0.3 : 0.5) * Math.exp(-(((c - sun.c) / (cols * 0.16)) ** 2));
        let a = (h.goal === -2 ? 0.13 : h.goal === -1 ? 0.4 : 0.38 + 0.34 * h.near) * (0.4 + 0.6 * Math.exp(-under / 3.5)) * light * (c > nowCol ? 0.6 : 1);
        if (h.goal >= 0 && h.goal === (hover >= 0 ? hover : live.current.goals.findIndex((g) => g.id === live.current.open))) a = a * 1.5 + 0.15;
        return [a + 0.3 * near, "v", 0.34 + 0.1 * near];
      }
      // The lamp of the thing in front is the brightest, the one for the rest is a ring, and amber is only ever a lamp.
      for (const [n, b] of beacons.entries()) {
        const d = Math.abs(c - b) + Math.abs(rows - r - lampAt(b));
        const first = waits[n]?.id === live.current.front;
        if (d <= 1 && (d || waits[n])) return [(d ? 0.45 : 1) * (first ? 1 : 0.6), "a", first ? 0.4 : 0.34];
      }
      const over = rows - r - land;
      // Early and late the light lies warm along the land on the sun's side.
      const warm = sun.low ** 2 * 0.3 * Math.max(0, 1 - over / (rows * 0.3)) ** 2 * Math.exp(-(((c - sun.c) / (cols * 0.3)) ** 2));
      if (warm > 0.02) return [0.04 + warm + 0.25 * near, "s", 0.26 + 0.1 * near];
      // A few stars at night, kept out of the upper left where the page's words stand.
      if (sun.night && r < rows * 0.6 && (c > cols * 0.62 || r > rows * 0.45) && scatter(c, r) > 0.985) return [0.2 + 0.3 * scatter(r, c), "dot", 0.2];
      return [0.03 + 0.05 * (r / rows) ** 2 + 0.25 * near, "dot", 0.22 + 0.12 * near];
    };
    /** Draws the dots of one part of the picture again, and nothing outside it. */
    const paint = (c0 = 0, r0 = 0, c1 = cols - 1, r1 = rows - 1) => {
      const g = cv.getContext("2d");
      if (!g || cols < 4 || document.hidden) return;
      [c0, r0, c1, r1] = [Math.max(0, c0), Math.max(0, r0), Math.min(cols - 1, c1), Math.min(rows - 1, r1)];
      const k = devicePixelRatio || 1;
      g.setTransform(k, 0, 0, k, 0, 0);
      g.clearRect(c0 * PITCH, r0 * PITCH, (c1 - c0 + 1) * PITCH, (r1 - r0 + 1) * PITCH);
      for (let c = c0; c <= c1; c++)
        for (let r = r0; r <= r1; r++) {
          const [a, q, size] = scene(c, r);
          g.fillStyle = `rgba(${ink[q]},${Math.min(1, a)})`;
          g.beginPath();
          g.arc((c + 0.5) * PITCH, (r + 0.5) * PITCH, PITCH * size, 0, 7);
          g.fill();
        }
    };
    const around = (p: { c: number; r: number }, by: number) => paint(p.c - by, p.r - by, p.c + by, p.r + by);
    /** Draws the sun or moon and the light around it on its own small canvas, laid over its place, so its slow breathing never touches the big one. */
    const paintSun = () => {
      const [cv2, k, side] = [sunCanvas.current!, devicePixelRatio || 1, (2 * HALO + 1) * PITCH];
      const g = cv2.getContext("2d");
      if (!g || cols < 4) return;
      if (cv2.width !== side * k) [cv2.width, cv2.height, cv2.style.width, cv2.style.height] = [side * k, side * k, `${side}px`, `${side}px`];
      const at = Math.round(sun.r + (1 - grow) * 5);
      cv2.style.transform = `translate(${(sun.c - HALO) * PITCH}px, ${(at - HALO) * PITCH}px)`;
      g.setTransform(k, 0, 0, k, 0, 0);
      g.clearRect(0, 0, side, side);
      for (let x = -HALO; x <= HALO; x++)
        for (let y = -HALO; y <= HALO; y++) {
          const away = Math.hypot(x, y);
          if (hillAt(sun.c + x, at + y)) continue;
          const disc = sun.night ? away <= 2.6 && Math.hypot(x - 1.4, y + 0.8) > 2.1 : away <= 2.3;
          const glow = Math.max(0, 1 - away / (6 + 5 * sun.low)) ** 2 * (0.5 + 0.1 * pulse);
          if (!disc && glow < 0.02) continue;
          g.fillStyle = `rgba(${ink.s},${disc ? 1 : glow})`;
          g.beginPath();
          g.arc((x + HALO + 0.5) * PITCH, (y + HALO + 0.5) * PITCH, PITCH * (disc ? 0.43 : 0.26 + 0.08 * Math.min(1, glow * 2)), 0, 7);
          g.fill();
        }
    };
    /** One tick: the whole picture while the hills rise, and after that only the sun's small canvas, once a second. Nothing is drawn while the window is hidden, and nothing moves while it is not the one in use. */
    let timer: ReturnType<typeof setTimeout> | undefined;
    const tick = () => {
      timer = undefined;
      if (document.hidden) return;
      const idle = still || !document.hasFocus();
      if (Date.now() - built > 60_000 || theme !== (document.documentElement.dataset.theme ?? "") || Math.floor(cv.parentElement!.clientWidth / PITCH) !== cols || Math.floor(cv.parentElement!.clientHeight / PITCH) !== rows) {
        build();
        paint();
      }
      const u = idle ? 1 : Math.min(1, (Date.now() - born) / ARRIVES_MS);
      if (grow !== 1 || u < 1) {
        // The hills come up a little too far and settle.
        grow = u === 1 ? 1 : 1 + 2.4 * (u - 1) ** 3 + 1.4 * (u - 1) ** 2;
        paint();
      } else if (!idle) pulse = Math.sin(Date.now() / 1500);
      paintSun();
      if (!idle) timer = setTimeout(tick, u < 1 ? MOVING_MS : RESTING_MS);
    };
    const wake = () => {
      if (timer !== undefined || document.hidden) return;
      paint();
      tick();
    };
    const sleep = () => {
      clearTimeout(timer);
      timer = undefined;
    };
    /** Lights the dots under the pointer and says the time there, and the goal when it is on a hill. */
    let last = 0;
    const move = (e: PointerEvent) => {
      // Over a lamp the words are the lamp's own, set by its button.
      if (Date.now() - last < MOVING_MS || cols < 4 || (e.target as Element).closest?.("[data-lamp]")) return;
      last = Date.now();
      const box = cv.getBoundingClientRect();
      const [c, r] = [Math.floor((e.clientX - box.left) / PITCH), Math.floor((e.clientY - box.top) / PITCH)];
      const [was, wasOver] = [point, hover];
      point = c >= 0 && c < cols && r >= 0 && r < rows && free(e) ? { c, r } : undefined;
      const goal = point ? (hillAt(c, r)?.[0].goal ?? -3) : -3;
      hover = goal >= 0 ? goal : -1;
      const said = words.current!;
      const near = point && rows - r <= Math.max(...hills.map((h) => h.tops[c])) + 4;
      said.style.opacity = near ? "1" : "0";
      document.body.style.cursor = hover >= 0 ? "pointer" : "";
      if (near) {
        said.textContent = [new Date(first + c * each).toLocaleTimeString([], { hour: "numeric", minute: "2-digit" }), hover >= 0 ? live.current.goals[hover]?.name : goal === -2 ? far : ""].filter(Boolean).join(" · ");
        said.style.transform = `translate(${Math.min(box.width - 260, Math.max(8, e.clientX - box.left + 14))}px, ${e.clientY - box.top - 34}px)`;
      }
      // A hill lights up by drawing only the part of the land it stands on again.
      if (hover !== wasOver) for (const g of [wasOver, hover]) if (g >= 0) paint(span(g)[0], rows - Math.ceil(land + rows * 0.2 + goals.length * 1.7 + 3), span(g)[1], rows - 1);
      if (was) around(was, REACH);
      if (point) around(point, REACH);
    };
    const press = (e: MouseEvent) => {
      if (hover >= 0 && free(e) && live.current.goals[hover]) live.current.onPick(live.current.goals[hover].id);
    };
    repaint.current = () => (place(), paint(), paintSun());
    build();
    tick();
    document.addEventListener("visibilitychange", wake);
    addEventListener("focus", wake);
    addEventListener("blur", sleep);
    document.addEventListener("pointermove", move);
    document.addEventListener("click", press);
    const sized = typeof ResizeObserver === "function" ? new ResizeObserver(() => (timer === undefined ? tick() : undefined)) : undefined;
    sized?.observe(cv.parentElement!);
    return () => {
      clearTimeout(timer);
      sized?.disconnect();
      document.body.style.cursor = "";
      document.removeEventListener("visibilitychange", wake);
      removeEventListener("focus", wake);
      removeEventListener("blur", sleep);
      document.removeEventListener("pointermove", move);
      document.removeEventListener("click", press);
    };
  }, [key]);
  return (
    <div className={`absolute inset-0 overflow-hidden transition-opacity duration-500 ${className}`}>
      <canvas ref={canvas} aria-hidden="true" />
      <canvas ref={sunCanvas} aria-hidden="true" className="pointer-events-none absolute top-0 left-0" />
      {waits.map((w, n) => (
        <button key={w.id} ref={(el) => void (lamps.current[n] = el)} type="button" data-lamp aria-label={`Waits for you: ${w.subject}`} aria-current={w.id === front} className="absolute top-0 left-0 z-10 size-8 rounded-full outline-none focus-visible:ring-2 focus-visible:ring-ring" onClick={() => onFront(w.id)} onKeyDown={(e) => step(e, n)} onPointerEnter={() => peek(n, true)} onPointerLeave={() => peek(n, false)} onFocus={() => peek(n, true)} onBlur={() => peek(n, false)} />
      ))}
      {more > 0 ? <button ref={(el) => void (lamps.current[waits.length] = el)} type="button" data-lamp aria-label={`${more} more wait for you. Open everything`} className="absolute top-0 left-0 z-10 size-8 rounded-full outline-none focus-visible:ring-2 focus-visible:ring-ring" onClick={onMore} onKeyDown={(e) => step(e, waits.length)} onPointerEnter={() => peek(waits.length, true)} onPointerLeave={() => peek(waits.length, false)} onFocus={() => peek(waits.length, true)} onBlur={() => peek(waits.length, false)} /> : null}
      <p ref={words} aria-hidden="true" className="pointer-events-none absolute top-0 left-0 max-w-[250px] truncate rounded-md bg-background/90 px-2 py-1 text-base text-foreground opacity-0 shadow-sm transition-opacity duration-150" />
    </div>
  );
}
