/** The one dark surface behind the bar and the card. It springs to the size of whatever is laid out on it, so every change of state is the same object growing or shrinking. */

/** The two springs, one for the open box and one for the pill. The box's is critically damped and is within a hundredth of its size, sideways and down together, 170 ms after it starts. */
const OPEN = { k: 1600, d: 80 };
const PILL = { k: 560, d: 46 };
/** The contents start to show this long after a change begins, and take this long. */
const ENTER = { delay: 50, duration: 140 };
const LEAVE_MS = 80;

export interface Surface {
  /** Fades new contents in, rising a little. */
  enter(...els: Element[]): void;
  /** Fades contents out ahead of the surface. Resolves when they are gone. */
  leave(...els: Element[]): Promise<unknown>;
}

/** Input: the surface, the sheet laid out on it, whether motion is reduced, and who is told each time the sheet has changed size. */
export function createSurface(el: HTMLElement, sheet: HTMLElement, reduce: boolean, sized: () => void = () => {}): Surface {
  const at = [0, 0, 0];
  const speed = [0, 0, 0];
  let to = [0, 0, 0];
  let spring = PILL;
  let full = [0, 0];
  let raf = 0;
  /** Whether the surface is turning from the pill into the box or back, which is when its contents wait for it. */
  let turning = false;
  let box = false;
  let last = 0;

  const paint = () => {
    el.style.width = `${at[0]}px`;
    el.style.height = `${at[1]}px`;
    el.style.borderRadius = `${at[2]}px`;
    // New contents show only once the surface covers them; a box that only grows or shrinks keeps what it shows.
    const cover = Math.min(at[0] / full[0], at[1] / full[1]);
    if (cover >= 1) turning = false;
    sheet.style.opacity = turning ? `${Math.max(0, Math.min(1, (cover - 0.93) / 0.07))}` : "1";
  };
  const frame = (now: number) => {
    const dt = Math.min(0.064, last ? (now - last) / 1000 : 1 / 60);
    last = now;
    for (let left = dt; left > 0; left -= 0.004) {
      const h = Math.min(left, 0.004);
      for (let i = 0; i < 3; i++) {
        speed[i] += (spring.k * (to[i] - at[i]) - spring.d * speed[i]) * h;
        at[i] += speed[i] * h;
      }
    }
    const moving = to.some((t, i) => Math.abs(t - at[i]) > 0.4 || Math.abs(speed[i]) > 8);
    if (!moving) to.forEach((t, i) => ((at[i] = t), (speed[i] = 0)));
    paint();
    raf = moving ? requestAnimationFrame(frame) : 0;
  };
  /** Keeps the current size and speed, so a change of mind midway turns around smoothly. */
  const aim = () => {
    const [width, height] = (full = [sheet.offsetWidth, sheet.offsetHeight]);
    sized();
    const next = [width, height, Math.min(height / 2, document.body.classList.contains("boxed") ? 24 : height / 2)];
    if (next.every((v, i) => v === to[i])) return paint();
    const boxed = document.body.classList.contains("boxed");
    if (boxed !== box) turning = true;
    box = boxed;
    spring = document.body.classList.contains("boxed") ? OPEN : PILL;
    to = next;
    if (reduce || !at[0]) {
      to.forEach((t, i) => ((at[i] = t), (speed[i] = 0)));
      turning = false;
      paint();
    } else if (!raf) {
      last = 0;
      raf = requestAnimationFrame(frame);
    }
  };
  new ResizeObserver(aim).observe(sheet);

  return {
    enter(...els) {
      if (reduce) return;
      for (const e of els) {
        e.getAnimations?.().forEach((a) => a.id === "fade" && a.cancel());
        e.animate?.([{ opacity: 0, translate: "0 6px" }, { opacity: 1, translate: "0 0" }], { ...ENTER, fill: "backwards", id: "fade" });
      }
    },
    leave(...els) {
      if (reduce) return Promise.resolve();
      return Promise.all(els.map((e) => e.animate?.([{ opacity: getComputedStyle(e).opacity }, { opacity: 0 }], { duration: LEAVE_MS, fill: "forwards", id: "fade" }).finished.catch(() => {})));
    },
  };
}
