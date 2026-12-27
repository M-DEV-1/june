/** The field of dots that says June is busy. */

const COLS = 9;
const ROWS = 5;
/** The space from one dot to the next, in pixels. */
const PITCH = 5;

/** How bright a dot is t seconds on: an arrow of five columns that runs to the right. */
const lit = (c: number, r: number, t: number) => {
  const behind = ((t * 9) % 15) - 2 - c - Math.abs(r - 2) * 0.9;
  return behind >= 0 && behind < 5 ? 1 - behind * 0.2 : 0.1;
};

/** The ink of the theme on screen, read once per theme because reading styles every frame costs a style pass. */
let ink: { theme?: string; css: string } = { css: "" };

/** Draws the field at t seconds. */
export function dots(cv: HTMLCanvasElement, t: number): void {
  const k = devicePixelRatio || 1, w = COLS * PITCH, h = ROWS * PITCH;
  if (cv.width !== w * k || cv.height !== h * k) {
    cv.width = w * k;
    cv.height = h * k;
    cv.style.width = `${w}px`;
    cv.style.height = `${h}px`;
  }
  const g = cv.getContext("2d");
  if (!g) return;
  const theme = document.documentElement.dataset.theme;
  if (!ink.css || ink.theme !== theme) ink = { theme, css: `rgb(${getComputedStyle(cv).getPropertyValue("--px-v")})` };
  g.setTransform(k, 0, 0, k, 0, 0);
  g.clearRect(0, 0, w, h);
  g.fillStyle = ink.css;
  for (let c = 0; c < COLS; c++)
    for (let r = 0; r < ROWS; r++) {
      g.globalAlpha = lit(c, r, t);
      g.beginPath();
      g.arc((c + 0.5) * PITCH, (r + 0.5) * PITCH, PITCH * 0.34, 0, 7);
      g.fill();
    }
}
