/** The one surface June's bar is drawn on. It springs to the size of whatever is laid out on it, so every change of state is the same object growing or shrinking. */

/** The spring of the design: it runs a fiftieth of the change past its size and turns back 250 ms after it starts. */
const SPRING = { k: 390, d: 30.7 };

/** Input: the surface, the sheet laid out on it, whether motion is reduced, and who is told each time the surface or the sheet has changed size. Output: what ends it. */
export function createSurface(el: HTMLElement, sheet: HTMLElement, reduce: boolean, sized: () => void): () => void {
  const at = [0, 0];
  const speed = [0, 0];
  let to = [0, 0];
  let raf = 0;
  let last = 0;

  /** Even sizes, so the centred surface and its dots stand on whole pixels. */
  const paint = () => {
    el.style.width = `${Math.round(at[0] / 2) * 2}px`;
    el.style.height = `${Math.round(at[1] / 2) * 2}px`;
    sized();
  };
  const rest = () => to.forEach((t, i) => ((at[i] = t), (speed[i] = 0)));
  const frame = (now: number) => {
    const dt = Math.min(0.064, last ? (now - last) / 1000 : 1 / 60);
    last = now;
    for (let left = dt; left > 0; left -= 0.004) {
      const h = Math.min(left, 0.004);
      for (let i = 0; i < 2; i++) {
        speed[i] += (SPRING.k * (to[i] - at[i]) - SPRING.d * speed[i]) * h;
        at[i] += speed[i] * h;
        // A height that shrinks stops at its size, since a pill can get no lower than its dots.
        if (i && speed[i] < 0 && at[i] < to[i]) [at[i], speed[i]] = [to[i], 0];
      }
    }
    const moving = to.some((t, i) => Math.abs(t - at[i]) > 0.5 || Math.abs(speed[i]) > 60);
    if (!moving) rest();
    paint();
    raf = moving ? requestAnimationFrame(frame) : 0;
  };
  /** Keeps the current size and speed, so a change of mind midway turns around smoothly. */
  const aim = () => {
    to = [sheet.offsetWidth, sheet.offsetHeight];
    if (reduce || !at[0]) {
      rest();
      paint();
    } else if (!raf) {
      sized();
      last = 0;
      raf = requestAnimationFrame(frame);
    }
  };
  const watch = new ResizeObserver(aim);
  watch.observe(sheet);
  return () => {
    watch.disconnect();
    cancelAnimationFrame(raf);
  };
}
