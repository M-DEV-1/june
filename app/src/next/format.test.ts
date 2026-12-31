/** Tests for the minutes reader, which turns the daemon's minutes markdown into the lines the meeting page draws. */

import { describe, expect, it } from "vitest";

import type { Feature } from "./api";
import { backgroundFeatures, historyRows, keyOnClipboard, minutesLines, repeats } from "./format";

describe("reading the daemon's minutes", () => {
  it("reads the minutes into headings, bullets and paragraphs and drops the heading that repeats the title", () => {
    const lines = minutesLines(
      "# Standup\n\n## What was said\n- **Vexil** will send the file\nA plain sentence.\n",
      "Standup",
    );
    expect(lines).toMatchObject([
      { kind: "h", text: "What was said" },
      { kind: "bullet", text: "Vexil will send the file" },
      { kind: "text", text: "A plain sentence." },
    ]);
  });

  it('reads the real shape of "You now owe": the label names the list under it rather than being an item of it', () => {
    const owed = [
      "## Your part",
      "- **You now owe**",
      "  - Build a single Excel workbook of the Meridian statement patterns.",
      "  - Check the remaining rows against the template.",
    ].join("\n");
    expect(minutesLines(owed)).toMatchObject([
      { kind: "h", text: "Your part" },
      { kind: "label", text: "You now owe" },
      { kind: "bullet", text: "Build a single Excel workbook of the Meridian statement patterns." },
      { kind: "bullet", text: "Check the remaining rows against the template." },
    ]);
  });
});

describe("which features setup downloads by itself", () => {
  const feature = (id: string, state: Feature["state"], more: Partial<Feature> = {}): Feature => ({ id, title: id, variant: "cpu", download_bytes: 1, disk_bytes: 1, state, error: "", requires: [], needs_restart: false, background: true, ...more });

  it("takes the marked features that are not installed, a feature after the one it requires", () => {
    const list = [feature("transcribe", "not_installed"), feature("speakers", "not_installed", { requires: ["transcribe"] }), feature("memory", "not_installed", { background: false })];
    expect(backgroundFeatures(list).map((f) => f.id)).toEqual(["transcribe", "speakers"]);
  });

  it("leaves a feature whose requirement will not be downloaded, and one already installed or failed", () => {
    const list = [feature("transcribe", "not_installed", { background: false }), feature("speakers", "not_installed", { requires: ["transcribe"] }), feature("other", "installed"), feature("broken", "failed")];
    expect(backgroundFeatures(list)).toEqual([]);
  });

  it("takes a feature whose requirement is already installed", () => {
    const list = [feature("transcribe", "installed"), feature("speakers", "not_installed", { requires: ["transcribe"] })];
    expect(backgroundFeatures(list).map((f) => f.id)).toEqual(["speakers"]);
  });
});

describe("picking a Gemini key off the clipboard", () => {
  // The rule as the daemon sends it in GET /setup (plausibleKey in internal/ipc/setup.go).
  const rule = "^[A-Za-z0-9._\\-]{20,256}$";
  const key = "AIzaSy" + "x".repeat(33);

  it("takes a key by the daemon's rule, with the space around it trimmed", () => {
    expect(keyOnClipboard(`  ${key}\n`, rule)).toBe(key);
  });

  it("leaves other text alone", () => {
    for (const text of ["", "short", `${key}\nsecond line`, "two words that add up to a long line", `export GEMINI_API_KEY=${key}`]) {
      expect(keyOnClipboard(text, rule)).toBe("");
    }
  });

  it("takes nothing without a rule", () => {
    expect(keyOnClipboard(key, undefined)).toBe("");
    expect(keyOnClipboard(key, "[")).toBe("");
  });
});

describe("History's list", () => {
  const now = new Date("2026-03-10T18:00:00");
  const kept = {
    chats: [{ id: "c", title: "Fares", brain: "", last: "Both refundable", updated: "2026-03-10T09:00:00" }],
    meetings: [{ id: "m", title: "Standup", when: "2026-03-09T10:00:00", duration_s: 900, attendees: [] }],
    days: [
      { date: "2026-03-10", has_page: false, seen: 4 },
      { date: "2026-03-09", has_page: true, meetings: 1 },
    ],
  } as unknown as Parameters<typeof historyRows>[0];

  it("is by date, with a day above the rest of its date only once it is written", () => {
    expect(historyRows(kept, undefined, "", now).map((r) => r.id)).toEqual(["c", "2026-03-10", "2026-03-09", "m"]);
  });

  it("keeps one kind, and what a search finds in any of them", () => {
    expect(historyRows(kept, "meetings", "", now).map((r) => r.id)).toEqual(["m"]);
    expect(historyRows(kept, undefined, "refundable", now).map((r) => r.id)).toEqual(["c"]);
    expect(historyRows(kept, undefined, "march", now).map((r) => r.kind)).toEqual(["days", "days"]);
  });
});

describe("a question under its subject", () => {
  it("is a repeat only when more than half of its telling words are in the subject already", () => {
    expect(repeats("Old backups take 41 GB. May I delete them now?", "Decide whether to delete old backups; the old backups take 41 GB.")).toBe(true);
    expect(repeats("Shall I raise the timeout or mock the clock?", "Flaky login test")).toBe(false);
    expect(repeats("May I?", "Merge the parser")).toBe(false);
  });
});
