/** The one dark surface behind the bar and the card. It springs to the size of whatever is laid out on it, so every change of state is the same object growing or shrinking. */

/** Spring stiffness and damping: growing overshoots by under 2% and settles in about 320 ms, shrinking does not overshoot and takes about 220 ms. */
const GROW = { w: 20, z: 0.8 };
const SHRINK = { w: 28, z: 1 };
/** The contents start to show this long after a change begins, and take this long. */
const ENTER = { delay: 145, duration: 175 };
const LEAVE_MS = 80;

export interface Surface {
  /** Fades new contents in, rising a little. */
  enter(...els: Element[]): void;
  /** Fades contents out ahead of the surface. Resolves when they are gone. */
  leave(...els: Element[]): Promise<unknown>;
}

export function createSurface(el: HTMLElement, sheet: HTMLElement, reduce: boolean): Surface {
  const at = [0, 0, 0];
  const speed = [0, 0, 0];
  let to = [0, 0, 0];
  let spring = GROW;
  let full = [0, 0];
  let raf = 0;
  let last = 0;

  const paint = () => {
    el.style.width = `${at[0]}px`;
    el.style.height = `${at[1]}px`;
    el.style.borderRadius = `${at[2]}px`;
    // The contents show only once the surface covers them, so nothing is ever seen cut off.
    const cover = Math.min(at[0] / full[0], at[1] / full[1]);
    sheet.style.opacity = `${Math.max(0, Math.min(1, (cover - 0.93) / 0.07))}`;
  };
  const frame = (now: number) => {
    const dt = Math.min(0.064, last ? (now - last) / 1000 : 1 / 60);
    last = now;
    for (let left = dt; left > 0; left -= 0.004) {
      const h = Math.min(left, 0.004);
      for (let i = 0; i < 3; i++) {
        speed[i] += (spring.w * spring.w * (to[i] - at[i]) - 2 * spring.z * spring.w * speed[i]) * h;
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
    const next = [width, height, Math.min(height / 2, document.body.classList.contains("open") ? 16 : 26)];
    if (next.every((v, i) => v === to[i])) return paint();
    spring = next[0] * next[1] >= to[0] * to[1] ? GROW : SHRINK;
    to = next;
    if (reduce || !at[0]) {
      to.forEach((t, i) => ((at[i] = t), (speed[i] = 0)));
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
