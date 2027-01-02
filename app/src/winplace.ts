import type { LogicalSize, PhysicalPosition, PhysicalSize } from "@tauri-apps/api/dpi";

/**
 * The subset of a Tauri window's API this module touches, factored out so the show/hide,
 * placement and focus-timing logic can be tested with a fake window instead of a real one.
 */
export interface WinLike {
  isVisible(): Promise<boolean>;
  show(): Promise<void>;
  hide(): Promise<void>;
  setPosition(pos: PhysicalPosition): Promise<void>;
  setSize(size: LogicalSize | PhysicalSize): Promise<void>;
  /** The window's own scale factor, which is what one of its CSS pixels is worth. */
  scaleFactor(): Promise<number>;
}

/** A rectangle in physical pixels on the desktop, where x and y are its top-left corner relative to the whole multi-monitor desktop, not relative to the monitor it sits on. */
export interface Rect {
  x: number;
  y: number;
  width: number;
  height: number;
}

/** The parts of Tauri's Monitor this module reads. Every coordinate is in physical pixels relative to the whole desktop, so a second monitor to the right of a 1920-wide primary has position.x = 1920. */
export interface MonitorLike {
  position: { x: number; y: number };
  size: { width: number; height: number };
  workArea?: { position: { x: number; y: number }; size: { width: number; height: number } };
  scaleFactor: number;
}

/** The area of a monitor a window may use: its work area when the desktop reports one, which already excludes any panel or dock that reserves space, and otherwise the whole monitor. Input: a monitor. Output: the usable rectangle in physical desktop coordinates. */
export function usableArea(monitor: MonitorLike): Rect {
  const area = monitor.workArea;
  if (area && area.size.width > 0 && area.size.height > 0) {
    return { x: area.position.x, y: area.position.y, width: area.size.width, height: area.size.height };
  }
  return { x: monitor.position.x, y: monitor.position.y, width: monitor.size.width, height: monitor.size.height };
}

/** The gap between the top bar and the bar window, in logical pixels. */
const BAR_GAP = 0;

/** Where the bar's window goes: centred just under the top bar of the given monitor. Input: that monitor and the window's logical size. Output: the window's top-left corner in physical desktop coordinates. */
export function barPlacement(monitor: MonitorLike, logical: { width: number; height: number }): { x: number; y: number } {
  const area = usableArea(monitor);
  const scale = monitor.scaleFactor || 1;
  return { x: Math.round(area.x + (area.width - logical.width * scale) / 2), y: Math.round(area.y + BAR_GAP * scale) };
}
