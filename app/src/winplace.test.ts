import { describe, expect, it } from "vitest";
import { barPlacement } from "./winplace";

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
