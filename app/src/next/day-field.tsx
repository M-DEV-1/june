/** The picture behind the Work page: the owner's day as a land of dots that fills the window. Each goal is a hill where it was worked on, the nearest and brightest the one worked on last, and the hour is a sun or moon that travels over them. */

import { useEffect, useRef } from "react";

import type { Day, Stretch } from "./api";
import { isoDay } from "./format";

/** How far apart the dots are in pixels, and the hour the day starts at when nothing was seen earlier. */
const [PITCH, FIRST_HOUR] = [8, 6];
/** How long the pointer stays on a hill before the hill answers, so one that is only passed over draws nothing, how often the sun moves on, and how often at most a window that changes size is drawn again, in milliseconds. */
const [POINTED_MS, SUN_MS, SETTLED_MS] = [80, 60_000, 100];
/** How many dots of light the sun has around it, how many columns apart two lamps stand at least, and how many minutes a stretch is. */
const [HALO, APART, STRETCH_MIN] = [13, 5, 10];

/** One hill: the goal it is for (-1 for the ground in front, -2 for yesterday far behind), its height in dots at each column, and how near it stands from 0 to 1. */
type Hill = { goal: number; tops: number[]; near: number };

/** A fixed number from 0 to 1 for each dot, the same every time, for the stars. */
const scatter = (c: number, r: number) => (((Math.sin(c * 127.1 + r * 311.7) * 43758.5) % 1) + 1) % 1;

/** The picture itself, and how each of its dots was last drawn. Both outlive the page, so coming back shows the picture at once and only the dots that changed are drawn. */
const picture = document.createElement("canvas");
picture.ariaHidden = "true";
let drawn: string[] = [];

/** Something that waits for the owner: its item, when it began to wait, and its subject in a few words. */
export type Wait = { id: string; at: string; subject: string };

/** Draws the day as a still picture: it is drawn when what it shows changes and once a minute, and nothing on it moves by itself. With `top`, the picture starts that many pixels down, below words it must keep clear of. Input: today's stretches and an earlier day's, the goals, what waits for the owner and which of those is in front, how many more wait than have a lamp, the goal that is open, whether the page's words need room so the hills stand lower, and what to do when a goal's hill, a waiting thing's lamp or the lamp for the rest is pressed. Output: a canvas that fills its parent, a small one for the sun, a lamp to press for each waiting thing, and a small line of words over the hill or lamp that is pointed at. */
export function DayField({ day, goals, waits, more = 0, front, open, low = false, top, onPick, onFront, onMore, className = "" }: { top?: number; day: Day[]; goals: { id: string; name: string }[]; waits: Wait[]; more?: number; front?: string; open?: string; low?: boolean; onPick: (goal: string) => void; onFront: (item: string) => void; onMore: () => void; className?: string }) {
  const place = useRef<HTMLDivElement>(null);
  const sunCanvas = useRef<HTMLCanvasElement>(null);
  const words = useRef<HTMLParagraphElement>(null);
  const lamps = useRef<(HTMLButtonElement | null)[]>([]);
  const live = useRef({ goals, open, low, front, onPick });
  live.current = { goals, open, low, front, onPick };
  const repaint = useRef<(lampsOnly: boolean) => void>(undefined);
  // Another thing in front changes only how bright the lamps are, so the land is left as it is.
  const land = useRef({ open, low });
  useEffect(() => {
    const same = land.current.open === open && land.current.low === low;
    land.current = { open, low };
    repaint.current?.(same);
  }, [open, low, front]);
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
    const cv = picture;
    if (cv.parentElement !== place.current) {
      place.current!.prepend(cv);
      // WebKit shows a canvas that was put back only once something is drawn on it, so a dot's room outside it is cleared.
      cv.getContext("2d")?.clearRect(-9, -9, 1, 1);
    }
    let [cols, rows, land, nowCol, first, each, far] = [0, 0, 0, 0, 0, 1, ""];
    let hills: Hill[] = [];
    let beacons: number[] = [];
    let lit: number[] = [];
    let ink: Record<string, string> = {};
    let sun = { c: 0, r: 0, low: 0, night: false };
    let hover = -1;
    /** Whether a pointer event is over the picture itself and not over the page's words or something that can be pressed. */
    const free = (e: Event) => !(e.target as Element).closest?.("button, a, input, textarea, summary, article, h1, p, [role=dialog]");
    /** How high the hill stands at a column. */
    const top = (h: Hill, c: number) => (h.goal === -1 ? h.tops[c] : land + (h.tops[c] - land) * (live.current.low ? 0.45 : 1));
    /** Whether the hill rises above the ground at a column, since beside its work it runs on flat. */
    const stands = (h: Hill, c: number) => h.tops[c] > land + 0.3;
    /** The nearest hill that covers a dot, and how far under its ridge the dot is. */
    const hillAt = (c: number, r: number): [Hill, number] | undefined => {
      for (let i = hills.length - 1; i >= 0; i--) if (rows - r <= top(hills[i], c)) return [hills[i], top(hills[i], c) - (rows - r)];
    };
    /** Works out the hills, the ground and where the sun stands from the day and the time now. */
    const build = () => {
      const box = cv.parentElement!.getBoundingClientRect();
      const k = devicePixelRatio || 1;
      [cols, rows] = [Math.floor(box.width / PITCH), Math.floor(box.height / PITCH)];
      if (cols < 4 || rows < 4 || !cv.getContext("2d")) return void (cols = 0);
      // As wide as the window, since a new size clears it and the rail coming or going would then draw every dot again.
      const [wide, high] = [Math.max(cols, Math.floor(innerWidth / PITCH)) * PITCH, rows * PITCH];
      if (cv.width !== Math.floor(wide * k) || cv.height !== Math.floor(high * k)) {
        [cv.width, cv.height, cv.style.width, cv.style.height] = [wide * k, high * k, `${wide}px`, `${high}px`];
        drawn = [];
      }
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
      // Before the picture's first hour the day has not begun, so now stands at its left edge.
      nowCol = Math.min(cols - 1, Math.max(0, colOf(now.getTime())));
      land = Math.max(4, Math.round(rows * 0.13));
      const [rise, most] = [rows * 0.2, Math.max(1, ...day.flatMap((d) => d.stretches.map((s) => s.seen)))];
      /** How much was seen at each column in some stretches, spread over its neighbours so a block of work becomes a rounded hill. */
      const shape = (spans: Stretch[], shift = 0) => {
        const raw = new Array<number>(cols).fill(0);
        for (const s of spans) for (let c = Math.max(0, colOf(Date.parse(s.at) + shift)); c <= Math.min(cols - 1, colOf(Date.parse(s.at) + shift + STRETCH_MIN * 60_000 - 1)); c++) raw[c] = Math.max(raw[c], s.seen / most);
        return raw.map((_, c) => {
          let [sum, weight] = [0, 0];
          for (let d = -10; d <= 10; d++) if (raw[c + d] !== undefined) [sum, weight] = [sum + raw[c + d] * Math.exp((-d * d) / 27), weight + Math.exp((-d * d) / 27)];
          return sum / weight;
        });
      };
      // The goals in the order they were last worked on, so the latest stands nearest.
      const order = [...new Set(today.map((s) => s.n))].sort((a, b) => Math.max(...today.filter((s) => s.n === a).map((s) => Date.parse(s.at))) - Math.max(...today.filter((s) => s.n === b).map((s) => Date.parse(s.at))));
      const hill = (goal: number, soft: number[], back: number, near: number): Hill => ({ goal, near, tops: soft.map((s, c) => land + rise * s ** 0.8 + (back + 0.7 * Math.sin(c * 0.55 + goal * 2.1) + 0.5 * Math.sin(c * 1.3 + back)) * Math.min(1, s * 5)) });
      hills = order.map((g, n) => hill(g, shape(today.filter((s) => s.n === g)), (order.length - 1 - n) * 3, order.length > 1 ? n / (order.length - 1) : 1));
      // Before noon the earlier day's hills stand far behind, faint, at the hours they were worked.
      if (now.getHours() < 12 && before?.stretches.length) hills.unshift(hill(-2, shape(before.stretches, midnight - new Date(`${before.date}T00:00`).getTime()), order.length * 3 + 2, 0));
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
      // The sun is always seen whole, also at the edges.
      sun = { c: Math.min(cols - 6, Math.max(5, nowCol)), r: Math.round(rows - ridge - 4 - height * rows * 0.08), low: night ? 0 : 1 - height, night };
      placeLamps();
    };
    /** How many dots above the lower edge a waiting thing's lamp stands. */
    const lampAt = (b: number) => Math.round(Math.max(...hills.map((h) => top(h, b))) + 3);
    /** Puts each lamp's button over its dots. */
    const placeLamps = () => beacons.forEach((b, n) => lamps.current[n] && (lamps.current[n]!.style.transform = `translate(${(b + 0.5) * PITCH - 16}px, ${(rows - lampAt(b) + 0.5) * PITCH - 16}px)`));
    /** How bright one dot is, in which colour and how big: the sun or moon and their light, a beacon, a hill, or the sky. */
    const scene = (c: number, r: number): [number, string, number] => {
      const hit = hillAt(c, r);
      if (hit) {
        const [h, under] = hit;
        const light = (sun.night ? 0.62 : 0.72) + (sun.night ? 0.3 : 0.5) * Math.exp(-(((c - sun.c) / (cols * 0.16)) ** 2));
        let a = (h.goal === -2 ? 0.13 : h.goal === -1 ? 0.4 : 0.38 + 0.34 * h.near) * (0.4 + 0.6 * Math.exp(-under / 6)) * light * (c > nowCol ? 0.6 : 1);
        if (h.goal >= 0 && stands(h, c) && h.goal === (hover >= 0 ? hover : live.current.goals.findIndex((g) => g.id === live.current.open))) a = a * 1.5 + 0.15;
        return [a, "v", 0.34];
      }
      // The lamp of the thing in front is the brightest, the one for the rest is a ring, and amber is only ever a lamp.
      for (let n = 0; n < beacons.length; n++) {
        const d = Math.abs(c - beacons[n]) + Math.abs(rows - r - lit[n]);
        const first = waits[n]?.id === live.current.front;
        if (d <= 1 && (d || waits[n])) return [(d ? 0.45 : 1) * (first ? 1 : 0.6), "a", first ? 0.4 : 0.34];
      }
      const over = rows - r - land;
      // Early and late the light lies warm along the land on the sun's side.
      const warm = sun.low ** 2 * 0.3 * Math.max(0, 1 - over / (rows * 0.3)) ** 2 * Math.exp(-(((c - sun.c) / (cols * 0.3)) ** 2));
      if (warm > 0.02) return [0.04 + warm, "s", 0.26];
      // A few stars at night, kept out of the upper left where the page's words stand.
      if (sun.night && r < rows * 0.6 && (c > cols * 0.62 || r > rows * 0.45) && scatter(c, r) > 0.995) return [0.2 + 0.3 * scatter(r, c), "dot", 0.2];
      return [0.03 + 0.05 * (r / rows) ** 2, "dot", 0.22];
    };
    /** Draws the dots of one part of the picture that no longer look as they were last drawn. */
    const paint = (c0 = 0, r0 = 0, c1 = cols - 1, r1 = rows - 1) => {
      const g = cv.getContext("2d");
      if (!g || cols < 4 || document.hidden) return;
      [c0, r0, c1, r1] = [Math.max(0, c0), Math.max(0, r0), Math.min(cols - 1, c1), Math.min(rows - 1, r1)];
      const k = devicePixelRatio || 1;
      g.setTransform(k, 0, 0, k, 0, 0);
      lit = beacons.map(lampAt);
      // One small fill for each dot, since WebKit takes seven times as long over one large path of them all.
      let was = "";
      for (let c = c0; c <= c1; c++)
        for (let r = r0; r <= r1; r++) {
          const [a, q, size] = scene(c, r);
          const look = `rgba(${ink[q]},${Math.min(1, a).toFixed(2)})`;
          const at = c * rows + r;
          if (drawn[at] === look + size) continue;
          if (drawn[at]) g.clearRect(c * PITCH, r * PITCH, PITCH, PITCH);
          drawn[at] = look + size;
          if (look !== was) g.fillStyle = was = look;
          g.beginPath();
          g.arc((c + 0.5) * PITCH, (r + 0.5) * PITCH, PITCH * size, 0, 7);
          g.fill();
        }
    };
    /** Draws the sun or moon and the light around it on its own small canvas, laid over its place. */
    const paintSun = () => {
      const [cv2, k, side] = [sunCanvas.current!, devicePixelRatio || 1, (2 * HALO + 1) * PITCH];
      const g = cv2.getContext("2d");
      if (!g || cols < 4) return;
      if (cv2.width !== side * k) [cv2.width, cv2.height, cv2.style.width, cv2.style.height] = [side * k, side * k, `${side}px`, `${side}px`];
      const at = sun.r;
      cv2.style.transform = `translate(${(sun.c - HALO) * PITCH}px, ${(at - HALO) * PITCH}px)`;
      g.setTransform(k, 0, 0, k, 0, 0);
      g.clearRect(0, 0, side, side);
      for (let x = -HALO; x <= HALO; x++)
        for (let y = -HALO; y <= HALO; y++) {
          const away = Math.hypot(x, y);
          if (hillAt(sun.c + x, at + y)) continue;
          const disc = sun.night ? away <= 3.4 && Math.hypot(x - 1.8, y + 1.1) > 2.8 : away <= 3.1;
          const glow = Math.max(0, 1 - away / (8 + 5 * sun.low)) ** 2 * 0.5;
          if (!disc && glow < 0.02) continue;
          g.fillStyle = `rgba(${ink.s},${disc ? 1 : glow})`;
          g.beginPath();
          g.arc((x + HALO + 0.5) * PITCH, (y + HALO + 0.5) * PITCH, PITCH * (disc ? 0.43 : 0.26 + 0.08 * Math.min(1, glow * 2)), 0, 7);
          g.fill();
        }
    };
    /** Draws everything anew from the day and the time now. A hidden window is drawn when it is shown again. */
    let begun = false;
    const draw = () => {
      if (document.hidden) return;
      begun = true;
      build();
      paint();
      paintSun();
    };
    /** The hill a pointer event is on and the column it is at: -2 is the earlier day's, and -1 is none, as it is on the flat ground beside a goal's work. */
    const pointedAt = (e: MouseEvent) => {
      const box = cv.parentElement!.getBoundingClientRect();
      const [c, r] = [Math.floor((e.clientX - box.left) / PITCH), Math.floor((e.clientY - box.top) / PITCH)];
      const hill = c >= 0 && c < cols && r >= 0 && r < rows && free(e) ? hillAt(c, r)?.[0] : undefined;
      return { c, goal: hill && (hill.goal < 0 || stands(hill, c)) ? hill.goal : -1 };
    };
    /** Lights the hill that is pointed at and says its goal above it, and puts out the one before. */
    const answer = (goal: number, c: number) => {
      // The window can have become narrower since.
      if (c >= cols) return;
      const [was, said] = [hover, words.current!];
      hover = goal;
      said.style.opacity = goal === -1 ? "0" : "1";
      document.body.style.cursor = goal >= 0 ? "pointer" : "";
      if (goal !== -1) {
        said.textContent = goal === -2 ? far : (live.current.goals[goal]?.name ?? "");
        said.style.transform = `translate(${Math.min(cols * PITCH - 260, Math.max(8, c * PITCH - 20))}px, ${(rows - Math.max(...hills.map((h) => top(h, c)))) * PITCH - 40}px)`;
      }
      // Only the dots of the two hills are looked at again, since working out the whole land between takes longer than a frame.
      if (goal !== was) for (const h of hills) if (h.goal >= 0 && (h.goal === was || h.goal === goal)) h.tops.forEach((_, c) => stands(h, c) && paint(c, rows - Math.floor(top(h, c)), c, rows - land + 2));
    };
    /** Follows the pointer from hill to hill. Moving about on one hill, or anywhere else on the page, changes nothing. */
    let [aim, pointed]: [number | undefined, ReturnType<typeof setTimeout> | undefined] = [-1, undefined];
    const move = (e: PointerEvent) => {
      // Over a lamp the words are the lamp's own, set by its button.
      const lamp = (e.target as Element).closest?.("[data-lamp]");
      const { goal, c } = pointedAt(e);
      if (cols < 4 || (lamp ? undefined : goal) === aim) return;
      clearTimeout(pointed);
      aim = lamp ? undefined : goal;
      if (!lamp) pointed = setTimeout(answer, POINTED_MS, goal, c);
    };
    const leave = () => {
      clearTimeout(pointed);
      aim = -1;
      answer(-1, 0);
    };
    const press = (e: MouseEvent) => {
      const goal = live.current.goals[pointedAt(e).goal];
      if (goal) live.current.onPick(goal.id);
    };
    repaint.current = (lampsOnly) => {
      if (lampsOnly) return beacons.forEach((b) => paint(b - 1, rows - lampAt(b) - 1, b + 1, rows - lampAt(b) + 1));
      placeLamps();
      paint();
      paintSun();
    };
    // The words come first: the picture is drawn once they are on the screen.
    let drawing = requestAnimationFrame(() => (drawing = requestAnimationFrame(draw)));
    const timer = setInterval(draw, SUN_MS);
    document.addEventListener("visibilitychange", draw);
    document.addEventListener("pointermove", move);
    document.addEventListener("click", press);
    document.documentElement.addEventListener("pointerleave", leave);
    // A new size is drawn right after its first frame, and while it goes on changing no oftener than every SETTLED_MS.
    let settling: ReturnType<typeof setTimeout> | undefined;
    const fit = () => {
      if (settling || !begun || (Math.floor(cv.parentElement!.clientWidth / PITCH) === cols && Math.floor(cv.parentElement!.clientHeight / PITCH) === rows)) return;
      settling = setTimeout(() => ((settling = undefined), fit()), SETTLED_MS);
      drawing = requestAnimationFrame(draw);
    };
    const sized = typeof ResizeObserver === "function" ? new ResizeObserver(fit) : undefined;
    sized?.observe(cv.parentElement!);
    const themed = new MutationObserver(draw);
    themed.observe(document.documentElement, { attributeFilter: ["data-theme"] });
    return () => {
      clearInterval(timer);
      clearTimeout(pointed);
      cancelAnimationFrame(drawing);
      clearTimeout(settling);
      sized?.disconnect();
      themed.disconnect();
      document.body.style.cursor = "";
      document.removeEventListener("visibilitychange", draw);
      document.removeEventListener("pointermove", move);
      document.removeEventListener("click", press);
      document.documentElement.removeEventListener("pointerleave", leave);
    };
  }, [key]);
  return (
    <div ref={place} className={`absolute inset-0 overflow-hidden ${className}`} style={top === undefined ? undefined : { top }}>
      <canvas ref={sunCanvas} aria-hidden="true" className="pointer-events-none absolute top-0 left-0" />
      {waits.map((w, n) => (
        <button key={w.id} ref={(el) => void (lamps.current[n] = el)} type="button" data-lamp aria-label={`Waits for you: ${w.subject}`} aria-current={w.id === front} className="absolute top-0 left-0 z-10 size-8 rounded-full outline-none focus-visible:ring-2 focus-visible:ring-ring" onClick={() => onFront(w.id)} onKeyDown={(e) => step(e, n)} onPointerEnter={() => peek(n, true)} onPointerLeave={() => peek(n, false)} onFocus={() => peek(n, true)} onBlur={() => peek(n, false)} />
      ))}
      {more > 0 ? <button ref={(el) => void (lamps.current[waits.length] = el)} type="button" data-lamp aria-label={`${more} more wait for you. Open everything`} className="absolute top-0 left-0 z-10 size-8 rounded-full outline-none focus-visible:ring-2 focus-visible:ring-ring" onClick={onMore} onKeyDown={(e) => step(e, waits.length)} onPointerEnter={() => peek(waits.length, true)} onPointerLeave={() => peek(waits.length, false)} onFocus={() => peek(waits.length, true)} onBlur={() => peek(waits.length, false)} /> : null}
      <p ref={words} aria-hidden="true" className="pointer-events-none absolute top-0 left-0 max-w-[250px] truncate rounded-md bg-background/90 px-2 py-1 text-base text-foreground opacity-0 shadow-sm" />
    </div>
  );
}
