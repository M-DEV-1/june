import { describe, expect, it } from "vitest";
import { LogicalSize, PhysicalPosition, PhysicalSize } from "@tauri-apps/api/dpi";
import {
  fitWindow,
  hoverPlacement,
  barPlacement,
  monitorForPoint,
  placementFor,
  resolveContext,
  toggleWindow,
  usableArea,
  type Desktop,
  type MonitorLike,
  type PlaceContext,
  type WinLike,
} from "./winplace";

/** A WinLike that records every call made on it, so a test can assert exactly which window calls a sequence made and in what order. Input: whether the window starts visible. Output: the fake, with `calls` growing as methods are invoked and `sizes` holding the size objects setSize was handed, so a test can tell a logical size from a physical one. */
function fakeWin(startVisible: boolean): WinLike & { calls: string[]; sizes: (LogicalSize | PhysicalSize)[]; visible: boolean } {
  const win = {
    calls: [] as string[],
    sizes: [] as (LogicalSize | PhysicalSize)[],
    visible: startVisible,
    async scaleFactor() {
      return 1;
    },
    async isVisible() {
      return win.visible;
    },
    async show() {
      win.visible = true;
      win.calls.push("show");
    },
    async hide() {
      win.visible = false;
      win.calls.push("hide");
    },
    async setPosition(pos: PhysicalPosition) {
      win.calls.push(`setPosition(${pos.x},${pos.y})`);
    },
    async setSize(size: LogicalSize | PhysicalSize) {
      win.sizes.push(size);
      win.calls.push(`setSize(${size.width}x${size.height})`);
    },
  };
  return win;
}

/** Builds a monitor whose work area is the monitor minus a top panel, the usual GNOME arrangement. Input: the monitor's origin and size in physical pixels, the height of the top panel, and the scale factor. Output: the monitor. */
function monitor(x: number, y: number, width: number, height: number, panel = 32, scaleFactor = 1): MonitorLike {
  return {
    position: { x, y },
    size: { width, height },
    workArea: { position: { x, y: y + panel }, size: { width, height: height - panel } },
    scaleFactor,
  };
}

// The laptop screen this was written against: 1920x1080, a 32px GNOME top bar, and an auto-hiding dash-to-dock along the bottom whose 48px icons plus padding come to 64px of clearance.
const laptop = monitor(0, 0, 1920, 1080);
const laptopWork = { x: 0, y: 32, width: 1920, height: 1048 };
const bottomDock = { edge: "bottom" as const, clearance: 64 };

describe("hoverPlacement", () => {
  const win = { width: 720, height: 520 };

  it("places on a monitor whose origin is not zero rather than on the first screen", () => {
    // A second 1600x900 monitor to the right of the laptop starts at x = 1920, so every coordinate carries that offset.
    const second = monitor(1920, 0, 1600, 900);
    const work = usableArea(second);
    expect(work).toEqual({ x: 1920, y: 32, width: 1600, height: 868 });
    // x: 1920 + (1600 - 720) / 2. y: 32 + (804 - 520) / 2.
    expect(hoverPlacement(work, win, bottomDock)).toEqual({ x: 2360, y: 174 });
  });

  it("keeps a hover taller than the screen on screen", () => {
    const tall = { width: 720, height: 1200 };
    expect(hoverPlacement(laptopWork, tall, bottomDock)).toEqual({ x: 600, y: 32 });
  });

  it("steps around a side dock by centring in what is left of the width", () => {
    // A 64px left dock that hides itself: the window is centred in the remaining 1856, so its left edge is 64 + (1856 - 720) / 2, and it has the full 1048 of height.
    expect(hoverPlacement(laptopWork, win, { edge: "left", clearance: 64 })).toEqual({ x: 632, y: 296 });
  });
});

describe("monitorForPoint", () => {
  const second = monitor(1920, 0, 1600, 900);

  it("gives the seam between two monitors to the one that starts there", () => {
    expect(monitorForPoint([laptop, second], { x: 1920, y: 400 })).toBe(second);
    expect(monitorForPoint([laptop, second], { x: 1919, y: 400 })).toBe(laptop);
  });
});

describe("placementFor", () => {
  it("scales the window and the dock's clearance by the monitor's scale factor", () => {
    // A 2x monitor, 3840x2160 physical with a 64px physical panel: the 720x520 logical window is 1440x1040 physical and the 64 of dock is 128.
    const ctx: PlaceContext = { work: { x: 0, y: 64, width: 3840, height: 2096 }, scale: 2, dock: { edge: "bottom", clearance: 64 } };
    // The usable height is 2096 - 128 = 1968, so the window starts at 64 + (1968 - 1040) / 2.
    expect(placementFor(ctx, { width: 720, height: 520 })).toEqual({ x: 1200, y: 528 });
  });
});

/** A Desktop that answers from fixed values, so the monitor choice can be tested without a real screen. Input: the monitors, the pointer position (null if it cannot be read), and the monitor to fall back to. Output: the fake desktop. */
function fakeDesktop(monitors: MonitorLike[], pointer: { x: number; y: number } | null, focused: MonitorLike | null): Desktop {
  return {
    monitors: async () => monitors,
    pointer: async () => pointer,
    focused: async () => focused,
    dock: async () => bottomDock,
  };
}

describe("resolveContext", () => {
  const second = monitor(1920, 0, 1600, 900);
  const secondWork = { x: 1920, y: 32, width: 1600, height: 868 };

  it("falls back to the focused monitor when the pointer cannot be read", async () => {
    const ctx = await resolveContext(fakeDesktop([laptop, second], null, second));
    expect(ctx?.work).toEqual(secondWork);
  });
});

const ctx: PlaceContext = { work: laptopWork, scale: 1, dock: bottomDock };

describe("toggleWindow", () => {
  /** The options a show needs, all of them recording themselves on the window's call log. Input: the fake window and the context the open should resolve to. Output: the options and a count of focus requests. */
  function opts(win: ReturnType<typeof fakeWin>, context: PlaceContext | null) {
    const raise = { count: 0 };
    return {
      raise,
      opts: {
        beforeShow: async () => { win.calls.push("beforeShow"); },
        openContext: async () => { win.calls.push("openContext"); return context; },
        sizeToContent: async () => { win.calls.push("sizeToContent"); return { width: 720, height: 520 }; },
        raise: async () => { raise.count++; win.calls.push("raise"); },
        focusInput: () => { win.calls.push("focusInput"); },
      },
    };
  }

  it("positions a hidden window before showing it, so it never paints in the wrong place", async () => {
    const win = fakeWin(false);
    const o = opts(win, ctx);
    await toggleWindow(win, o.opts);
    expect(win.calls).toEqual([
      "beforeShow",
      "openContext",
      "sizeToContent",
      "setPosition(600,264)",
      "show",
      "raise",
      "focusInput",
    ]);
    expect(win.calls.indexOf("setPosition(600,264)")).toBeLessThan(win.calls.indexOf("show"));
    expect(o.raise.count).toBe(1);
    expect(win.calls.filter((c) => c === "setFocus")).toHaveLength(0);
  });

  it("still shows the window when no monitor could be resolved", async () => {
    const win = fakeWin(false);
    await toggleWindow(win, opts(win, null).opts);
    expect(win.calls).toEqual(["beforeShow", "openContext", "sizeToContent", "show", "raise", "focusInput"]);
  });

  // A throw anywhere in the placement sequence used to leave the hotkey looking dead: the window stayed hidden and the rejection surfaced only in the log.
  it("still shows the window when setPosition throws", async () => {
    const win = fakeWin(false);
    const o = opts(win, ctx);
    win.setPosition = async () => {
      throw new Error("the compositor refused");
    };
    await toggleWindow(win, o.opts);
    expect(win.calls).toEqual(["beforeShow", "openContext", "sizeToContent", "show", "raise", "focusInput"]);
    expect(win.visible).toBe(true);
  });
});

describe("fitWindow", () => {
  it("keeps a growing window centred", async () => {
    const win = fakeWin(true);
    await fitWindow(win, { width: 720, height: 700 }, true, ctx);
    // A window 180 taller starts 90 higher: 264 - 90.
    expect(win.calls).toEqual(["setSize(720x700)", "setPosition(600,174)"]);
  });

  // A LogicalSize is converted by Tauri with the window's own scale factor while the position is worked out with the pointer monitor's, so on a 1x + 2x desk the window was sized against one screen and placed against the other. Both numbers now come from the one scale factor in the context.
  it("sizes in physical pixels with the same monitor scale the position uses", async () => {
    const oneX = fakeWin(true);
    await fitWindow(oneX, { width: 720, height: 520 }, true, ctx);
    expect(oneX.sizes[0].type).toBe("Physical");
    expect([oneX.sizes[0].width, oneX.sizes[0].height]).toEqual([720, 520]);

    const twoX = fakeWin(true);
    const hidpi: PlaceContext = { work: { x: 0, y: 64, width: 3840, height: 2096 }, scale: 2, dock: bottomDock };
    await fitWindow(twoX, { width: 720, height: 520 }, true, hidpi);
    expect([twoX.sizes[0].width, twoX.sizes[0].height]).toEqual([1440, 1040]);
    // The physical size the window is given and the physical position it is moved to are now both in the 2x monitor's own pixels.
    expect(twoX.calls[1]).toBe("setPosition(1200,528)");
  });
});

describe("barPlacement", () => {
  it("centres the bar at the top of the work area, on whichever monitor and scale it is given", () => {
    for (const scale of [1, 2]) {
      const monitor = { position: { x: 1920, y: 0 }, size: { width: 2560, height: 1440 }, workArea: { position: { x: 1920, y: 32 }, size: { width: 2560, height: 1408 } }, scaleFactor: scale };
      const at = barPlacement(monitor, { width: 480, height: 340 });
      expect(at.y).toBe(32);
      expect(at.x + 240 * scale).toBe(1920 + 1280);
    }
  });
});
