/** The bar's dots, ported from the design. A state is [columns, rows, function], and the function says how bright a dot is and in which colour, from its column, row and seconds since the state began. */

/** How long the resting line's light stays on one dot, in seconds, and how many steps take it from before the first dot to past the last with its tail. */
export const [REST_STEP_S, REST_STEPS] = [0.16, 14];

export type Ink = "v" | "a" | "r" | "dot";
export type Block = "r" | "w" | "d" | "f";
type Px = (c: number, r: number, t: number, jobs: string, mic: number, speaker: number) => [number, Ink];

export const wave = (c: number, r: number, n: number, m: number, t: number, l: number) => {
  const mid = (m - 1) / 2;
  const h = l * Math.abs(Math.sin(c * 1.9 + t * 5.1) * 0.6 + Math.sin(c * 0.83 - t * 7.7) * 0.4) ** 0.8 * Math.sin((Math.PI * (c + 0.5)) / n) * (mid + 1.4) * 1.6;
  const o = Math.abs(r - mid);
  return o <= h ? 1 : o < 0.6 ? 0.5 : 0.1;
};
/** A heard level as the height of a wave, lifting quiet speech so it still moves. */
const loud = (level: number) => Math.min(1, Math.max(0, level)) ** 0.42;

/** A fixed number from 0 to 1 for each dot, so a field fills in a scattered order that is the same every time. */
const scatter = (c: number, r: number) => (((Math.sin(c * 127.1 + r * 311.7) * 43758.5) % 1) + 1) % 1;

export const D = {
  /* One light crosses the line once, a dot at a step with two fainter dots behind it, and leaves it level: the picture changes only when the light moves on a dot, so a pass is REST_STEPS frames. While something is there to read (jobs is "p") the last dot stays lit. */
  rest: [11, 1, (c, _r, t, jobs) => {
    const behind = Math.floor(t / REST_STEP_S) - 1 - c;
    return [Math.max(0.28 + (behind === 0 ? 0.5 : behind === 1 ? 0.26 : behind === 2 ? 0.1 : 0), jobs === "p" && c === 10 ? 0.72 : 0), "v"];
  }],
  think: [7, 7, (c, r, t) => {
    const x = c - 3, y = r - 3, d = Math.hypot(x, y), a = (Math.atan2(y, x) / 6.2832 + d * 0.13 + t * 0.75) % 1, p = 2.6 + Math.sin(t * 2.2) * 0.9;
    return [Math.max(0.08, (1 - ((a + 1) % 1) * 1.5) * (d < p + 0.6 ? 1 : 0.25)), "v"];
  }],
  act: [9, 5, (c, r, t) => {
    const o = ((t * 9) % 15) - 2 - c - Math.abs(r - 2) * 0.9;
    return [o >= 0 && o < 5 ? 1 - o * 0.2 : 0.1, "v"];
  }],
  listen: [17, 7, (c, r, t, _j, mic) => [wave(c, r, 17, 7, t, loud(mic)), "dot"]],
  speak: [17, 7, (c, r, t, _j, _m, speaker) => [wave(c, r, 17, 7, t, loud(speaker)), "v"]],
  rec: [13, 7, (c, r, t, _j, mic, speaker) => [wave(c, r, 13, 7, t, loud(Math.max(mic, speaker))), "r"]],
  /* One block for each job, each with its own pace. A waiting one is amber, a finished one still and a failed one red. */
  run: [19, 5, (c, r, t, jobs) => {
    const j = (c / 5) | 0, x = c % 5, k = jobs[j];
    if (x === 4 || !k) return [0, "v"];
    if (k === "d") return [0.55, "v"];
    if (k === "f") return [0.55, "r"];
    const b = (((Math.floor(t * (7 - j * 1.7)) - (r * 4 + x)) % 20) + 20) % 20;
    return [b < 7 ? 1 - b * 0.12 : 0.14, k === "w" ? "a" : "v"];
  }],
  /* The resting dots on the middle row of a field tall enough for a button beside them. */
  still: [11, 5, (c, r, t) => (r === 2 ? restDot(c, t) : [0, "v"])],
  /* Three dots that go out one a second: the time left to take something back. */
  count: [5, 5, (c, r, t) => [r !== 2 || c % 2 ? 0 : c / 2 < 3 - t ? 1 : 0.18, "v"]],
  wait: [7, 7, (c, r, t) => [Math.max(0.1, 1 - Math.abs(Math.hypot(c - 3, r - 3) - ((t * 2.1) % 5)) * 0.85), "a"]],
  /* The field fills from left to right, then lets go down to its middle line. */
  done: [11, 5, (c, r, t) => {
    const full = Math.min(1, Math.max(0, t * 24 - c - scatter(c, r) * 4));
    const left = Math.min(1, Math.max(0, 1 - (t - 1.1 - scatter(r, c) * 0.6) * 2.5));
    return [Math.max(0.1, full * left, r === 2 ? full * 0.6 : 0), "v"];
  }],
  /* A piece drops out of the line and stays below it. */
  fail: [11, 5, (c, r, t) => {
    const piece = c > 3 && c < 7;
    if (!piece) return [r === 2 ? 0.55 : 0.1, "v"];
    return [r === 2 + Math.min(2, Math.max(0, Math.floor((t - 0.3) * 4))) ? 1 : 0.1, "r"];
  }],
} satisfies Record<string, [number, number, Px]>;

/** How bright the resting pill's dot in column c is at t seconds, and its colour. */
function restDot(c: number, t: number): [number, Ink] {
  return D.rest[2](c, 0, t, "");
}

export type PixelId = keyof typeof D;

/** The columns a state shows. */
const columns = (id: PixelId, jobs: string) => (id === "run" ? Math.max(1, jobs.length) * 5 - 1 : D[id][0]);

/** The width in pixels of the field a state lights. */
export const fieldWidth = (id: PixelId, jobs: string) => columns(id, jobs) * 5;

/** The colours of the theme on screen, read once per theme because reading styles every frame costs a style pass. */
let inks: { theme?: string; col: Partial<Record<Ink, string>> } = { col: {} };

export function dots(cv: HTMLCanvasElement, id: PixelId, t: number, jobs = "", mic = 0, speaker = 0): void {
  const [, m, f] = D[id] as [number, number, Px];
  paint(cv, columns(id, jobs), m, (c, r) => f(c, r, t, jobs, mic, speaker));
}

/** Draws a field of n by m dots, p pixels apart, each as bright and in the colour that lit gives for its column and row. */
export function paint(cv: HTMLCanvasElement, n: number, m: number, lit: (c: number, r: number) => [number, Ink], p = 5): void {
  const k = devicePixelRatio || 1, w = n * p, h = m * p;
  if (cv.width !== w * k || cv.height !== h * k) {
    cv.width = w * k;
    cv.height = h * k;
    cv.style.width = `${w}px`;
    cv.style.height = `${h}px`;
  }
  const g = cv.getContext("2d");
  if (!g) return;
  const theme = document.documentElement.dataset.theme;
  if (inks.theme !== theme) inks = { theme, col: {} };
  g.setTransform(k, 0, 0, k, 0, 0);
  g.clearRect(0, 0, w, h);
  const { col } = inks;
  for (let c = 0; c < n; c++)
    for (let r = 0; r < m; r++) {
      const [a, q] = lit(c, r);
      if (a <= 0) continue;
      g.fillStyle = `rgba(${(col[q] ||= getComputedStyle(document.documentElement).getPropertyValue(`--px-${q}`))},${a})`;
      g.beginPath();
      g.arc((c + 0.5) * p, (r + 0.5) * p, p * 0.34, 0, 7);
      g.fill();
    }
}
