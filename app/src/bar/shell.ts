/** The desktop side of the bar: where its window stands, where it takes clicks, when it steps out of June's own picture of the screen, and who has the keyboard. */

import { PhysicalPosition, PhysicalSize } from "@tauri-apps/api/dpi";

import type { DaemonEvent } from "../shared/wire";
import * as daemon from "../daemon";
import { barPlacement, usableArea, type MonitorLike, type WinLike } from "../winplace";
import { onEvent, pressedOutside, refresh, type HoverStore } from "./events";
import { desk, hotkey } from "./june";
import { selectAway, selectLine } from "./shown";
import { h } from "./store";

/** How wide the window is where clicks pass through it, in logical pixels, which has room for the widest line, what the spring runs over and its shadow. */
const HOVER_WIDTH = 520;
/** How long nobody has touched the machine before the light rests, and how often that is looked at while it moves and while it rests, in milliseconds. */
const LEFT_ALONE_MS = 3 * 60_000;
const ALONE_LOOK_MS = 60_000;
const BACK_LOOK_MS = 2000;
/** The most room the pill takes when it grows by itself, in logical pixels around the middle of the top edge, with what the spring runs over: 388 wide, and 318 high for the longest draft under a question of three lines, 8 below the edge. */
const GROWS = { width: 392, height: 330 };
/** How long the owner's hands have been still before it does, and from when on nobody is taken to be there, in milliseconds. */
const HANDS_STILL_MS = 2000;
const NOBODY_THERE_MS = 60_000;
/** The room the window keeps around the bar for its shadow, beside it and above and below it, both sides together. */
const GUTTER = 36;
const MARGIN = 20;
/** How long after being told to leave a picture the bar comes back by itself, in milliseconds, when it is never told the picture is done. */
export const REVEAL_MS = 3000;

/** What the Tauri shell hands this module. Passed in rather than reached for, so all of it can be driven from a fake. */
export interface Shell {
  win: WinLike;
  raise: () => Promise<void>;
  /** Gives the keyboard back to the window that had it before `raise`. */
  release?: () => Promise<void>;
  /** Notes the window that has the keyboard and says whether there is one, and brings it to the front again. */
  remember?: () => Promise<boolean>;
  back?: () => Promise<void>;
  /** Where the pointer is on the desktop, in physical pixels. */
  pointer?: () => Promise<{ x: number; y: number }>;
  onToggle: (run: () => void) => void;
  /** Called when the pointer leaves the window, which the page itself is not always told. */
  onLeft?: (run: () => void) => void;
  /** Starts and stops telling of presses outside the window, and called on each, for a desktop where they do not take the keyboard. */
  watchPresses?: (on: boolean) => void;
  onPressOutside?: (run: () => void) => void;
  /** Called with true when the daemon is about to photograph the screen and false once it has. */
  onConceal?: (run: (hiding: boolean) => void) => void;
  /** Hands over each event the shell reads off the daemon's stream. Without it this page reads the stream itself. */
  onDaemonEvent?: (run: (ev: DaemonEvent) => void) => void;
  /** Keeps the bar on screen while it is closed. */
  bar?: {
    monitor: () => Promise<MonitorLike | null>;
    /** Lets only this rectangle take clicks. False means this system cannot. */
    clickable: (rect: [number, number, number, number]) => Promise<boolean>;
  };
}

/** Whether the bar has to leave the screen before June takes a picture of it: her face and dots hold nothing a picture could read, so only words, buttons or the open bar leave. */
export const leavesPicture = (open: boolean, line: { words: string }, buttons: boolean): boolean => open || line.words !== "" || buttons;

/** Joins the store to the desktop. Output: who is told that the bar on the page has changed size. */
export function wireWindow(store: HoverStore, shell: Shell): () => void {
  const { win } = shell;
  const failed = (what: string) => (e: unknown) => console.error(`june: ${what}`, e);
  /** Whether this system can pass clicks through part of a window. If it can, one window is placed once and never hidden, moved or resized. If it cannot, the window is only as big as the bar, and hidden while there is nothing to show. */
  let passes = false;
  let placed = "";
  /** The size or the clickable area last asked for, so an unchanged one is not asked for again, and its width and height. */
  let fitted = "";
  let taken = [0, 0];
  /** The window being sized and shown where it is not always up, which a raise waits for. */
  let showing: Promise<unknown> = Promise.resolve();
  /** Sizes the window and centres it under the main monitor's top bar, as tall as the work area when no height is given. */
  const place = async (width: number, height?: number): Promise<void> => {
    const monitor = await shell.bar?.monitor();
    if (!monitor) return;
    const area = usableArea(monitor);
    const scale = monitor.scaleFactor || 1;
    const key = JSON.stringify([area, scale, width, height]);
    if (key === placed) return;
    placed = key;
    await win.setSize(new PhysicalSize(Math.round(width * scale), height ? Math.round(height * scale) : area.height));
    const at = barPlacement(monitor, { width, height: height ?? 0 });
    await win.setPosition(new PhysicalPosition(at.x, at.y));
  };
  const fit = (): void => {
    const s = store.getState();
    const away = selectAway(s);
    const surface = document.getElementById("surface");
    // For a moment after a press nothing gets smaller, so a second click never falls through to the window below.
    const least = surface?.dataset.settling && !away ? taken : [0, 0];
    if (passes) {
      // What takes presses is what is seen, also while the surface is still growing or shrinking.
      const r = surface?.getBoundingClientRect();
      const [width, height] = [Math.max(least[0], Math.round(r?.width ?? 0)), Math.max(least[1], Math.round(r?.height ?? 0))];
      const rect: [number, number, number, number] = away || !r ? [0, 0, 0, 0] : [Math.round(r.left + (r.width - width) / 2), Math.round(r.top), width, height];
      taken = [rect[2], rect[3]];
      if (fitted === rect.join()) return;
      fitted = rect.join();
      return void shell.bar?.clickable(rect);
    }
    const sheet = document.getElementById("sheet");
    const [width, height] = [Math.max(least[0], sheet?.offsetWidth ?? 0), Math.max(least[1], sheet?.offsetHeight ?? 0)];
    taken = [width, height];
    const now = [away, s.open, selectLine(s).id === "rest", width, height].join();
    if (fitted === now) return;
    fitted = now;
    showing = (async () => {
      if (away || (!s.open && selectLine(s).id === "rest")) return win.hide();
      await place(width + GUTTER, height + MARGIN);
      await win.show();
    })().catch(failed("showing the bar failed"));
  };

  let concealed = false;
  let picturing = false;
  let overdue: ReturnType<typeof setTimeout> | undefined;
  const reads = () => leavesPicture(store.getState().open, selectLine(store.getState()), document.querySelector("#talk, #line button:not(.june)") !== null);
  const stepOut = (hiding: boolean): void => {
    // Where clicks pass the window stays mapped and only goes transparent. It is gone at once and comes back softly.
    if (passes) {
      document.body.style.transition = hiding ? "" : "opacity 150ms";
      document.body.style.opacity = hiding && reads() ? "0" : "";
      return;
    }
    void (async () => {
      if (hiding ? !reads() || concealed || !(await win.isVisible()) : !concealed) return;
      concealed = hiding;
      await (hiding ? win.hide() : win.show());
    })().catch(failed("could not step out of the picture"));
  };
  const pictured = (hiding: boolean): void => {
    clearTimeout(overdue);
    picturing = hiding;
    stepOut(hiding);
    // A picture whose end is never told must not keep the bar away.
    if (hiding) overdue = setTimeout(() => pictured(false), REVEAL_MS);
  };
  shell.onConceal?.(pictured);

  Object.assign(desk, {
    raise: async () => {
      await showing;
      await shell.raise().catch(failed("could not take the keyboard"));
    },
    release: () => void shell.release?.().catch(failed("could not give the keyboard back")),
    remember: async () => (await shell.remember?.()) === true,
    back: () => void shell.back?.(),
    over: async () => {
      const [at, monitor] = await Promise.all([shell.pointer?.().catch(() => undefined), shell.bar?.monitor()]);
      const r = document.getElementById("surface")?.getBoundingClientRect();
      if (!passes || !at || !monitor || !r) return undefined;
      const [spot, scale] = [barPlacement(monitor, { width: HOVER_WIDTH, height: 0 }), monitor.scaleFactor || 1];
      const [x, y] = [(at.x - spot.x) / scale, (at.y - spot.y) / scale];
      return x >= r.left && x <= r.right && y >= r.top && y <= r.bottom;
    },
    clear: async () => {
      const [owner, at, monitor] = await Promise.all([daemon.presence(), shell.pointer?.().catch(() => undefined), shell.bar?.monitor()]);
      if (!owner || !at || !monitor) return undefined;
      if (owner.full_screen || owner.idle_ms < HANDS_STILL_MS || owner.idle_ms > NOBODY_THERE_MS) return false;
      const [spot, scale] = [barPlacement(monitor, GROWS), monitor.scaleFactor || 1];
      return at.x < spot.x || at.x > spot.x + GROWS.width * scale || at.y > spot.y + GROWS.height * scale;
    },
  });
  if (shell.onDaemonEvent) {
    desk.events = () => {};
    shell.onDaemonEvent((ev) => void store.dispatch(onEvent(ev)));
  }
  shell.onLeft?.(() => store.getState().over && store.dispatch(h.left()));

  shell.onPressOutside?.(() => store.dispatch(pressedOutside()));

  let was = "";
  let held = false;
  store.subscribe(() => {
    const s = store.getState();
    if (held !== s.held) shell.watchPresses?.((held = s.held));
    const now = [s.open, selectAway(s), selectLine(s).id].join();
    if (now === was) return;
    // Connects again as it opens, and the monitor may have changed since.
    if (passes && s.open) void place(HOVER_WIDTH);
    was = now;
    fit();
    // Words or an open bar that appear while June takes her picture leave at once.
    if (picturing) stepOut(true);
  });
  // GTK can hand the whole window back to the pointer on a resize, so the clickable area is sent again.
  window.addEventListener("resize", () => {
    fitted = "";
    if (passes) void place(HOVER_WIDTH);
    fit();
  });

  const ready = (async () => {
    if (!shell.bar) return;
    passes = await shell.bar.clickable([0, 0, 1, 1]);
    document.body.toggleAttribute("data-tall", passes);
    if (!passes) return;
    fit();
    await place(HOVER_WIDTH);
    await win.show();
  })().catch(failed("showing the bar failed"));
  const look = async (): Promise<void> => {
    const alone = ((await daemon.presence())?.idle_ms ?? 0) > LEFT_ALONE_MS;
    if (alone !== store.getState().alone) store.dispatch(h.leftAlone(alone));
    setTimeout(look, alone ? BACK_LOOK_MS : ALONE_LOOK_MS);
  };
  setTimeout(look, ALONE_LOOK_MS);
  shell.onToggle(() => void ready.then(() => store.dispatch(hotkey())));
  void store.dispatch(refresh());
  return fit;
}
