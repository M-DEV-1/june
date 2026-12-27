/** June's pictures made of dots: the sound while she listens and speaks, and the field that says she is busy. A picture is [columns, rows, function], and the function says how bright a dot is and in which colour, from its column, row and seconds since it began. */

type Ink = "v" | "a" | "r" | "dot";
type Px = (c: number, r: number, t: number, mic: number, speaker: number) => [number, Ink];

const wave = (c: number, r: number, n: number, m: number, t: number, l: number) => {
  const mid = (m - 1) / 2;
  const h = l * Math.abs(Math.sin(c * 1.9 + t * 5.1) * 0.6 + Math.sin(c * 0.83 - t * 7.7) * 0.4) ** 0.8 * Math.sin((Math.PI * (c + 0.5)) / n) * (mid + 1.4) * 1.6;
  const o = Math.abs(r - mid);
  return o <= h ? 1 : o < 0.6 ? 0.5 : 0.1;
};
/** A heard level as the height of a wave, lifting quiet speech so it still moves. */
const loud = (level: number) => Math.min(1, Math.max(0, level)) ** 0.42;

export const D = {
  think: [7, 7, (c, r, t) => {
    const x = c - 3, y = r - 3, d = Math.hypot(x, y), a = (Math.atan2(y, x) / 6.2832 + d * 0.13 + t * 0.75) % 1, p = 2.6 + Math.sin(t * 2.2) * 0.9;
    return [Math.max(0.08, (1 - ((a + 1) % 1) * 1.5) * (d < p + 0.6 ? 1 : 0.25)), "v"];
  }],
  act: [9, 5, (c, r, t) => {
    const o = ((t * 9) % 15) - 2 - c - Math.abs(r - 2) * 0.9;
    return [o >= 0 && o < 5 ? 1 - o * 0.2 : 0.1, "v"];
  }],
  listen: [17, 7, (c, r, t, mic) => [wave(c, r, 17, 7, t, loud(mic)), "dot"]],
  speak: [17, 7, (c, r, t, _m, speaker) => [wave(c, r, 17, 7, t, loud(speaker)), "v"]],
} satisfies Record<string, [number, number, Px]>;

/** The colours of the theme on screen, read once per theme because reading styles every frame costs a style pass. */
let inks: { theme?: string; col: Partial<Record<Ink, string>> } = { col: {} };

/** Draws one of the pictures at t seconds, with its dots p pixels apart. */
export function dots(cv: HTMLCanvasElement, id: keyof typeof D, t: number, mic = 0, speaker = 0, p = 5): void {
  const [n, m, f] = D[id] as [number, number, Px];
  paint(cv, n, m, (c, r) => f(c, r, t, mic, speaker), p);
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
