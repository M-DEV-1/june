// @vitest-environment jsdom
import { describe, expect, it, vi } from "vitest";
import { barState, createBar, elapsed, latestWords, leavesPicture, PASS_MS, PAUSE_MS, type BarInput } from "./bar";
import { boxModel } from "./box";
import { REST_STEPS, wave } from "./pixels";
import { needs } from "./barwork";

const idle: BarInput = { notice: false, voice: "", done: false };
const call = { name: "Sync", startedAt: 0 };

describe("the bar", () => {
  it("shows the most important thing that is true", () => {
    expect(barState(idle).id).toBe("rest");
    expect(barState({ ...idle, call }).id).toBe("record");
    expect(barState({ ...idle, call, done: true }).id).toBe("record");
    expect(barState({ ...idle, done: true }).id).toBe("done");
    expect(barState({ ...idle, thinking: true }).id).toBe("think");
    expect(barState({ ...idle, call, done: true, voice: "thinking" }).id).toBe("think");
    expect(barState({ ...idle, voice: "speaking" }).id).toBe("speak");
    // A live voice session comes before a notice, and a notice before a call.
    expect(barState({ call, done: true, voice: "speaking", notice: true }).id).toBe("speak");
    expect(barState({ call, done: true, voice: "listening", notice: true }).id).toBe("listen");
    expect(barState({ call, done: true, voice: "", notice: true }).id).toBe("notice");
  });

  it("never lets a job or a question hide a call or a voice session", () => {
    const jobs = [{ id: "a", state: "running" as const, moves: 1 }];
    const ask = { id: "job:a", title: "", question: "?", dir: "" };
    expect(barState({ ...idle, jobs }).id).toBe("jobs");
    expect(barState({ ...idle, jobs, ask }).id).toBe("ask");
    expect(barState({ ...idle, jobs, ask, answer: true }).id).toBe("ask");
    for (const done of [false, true]) expect(barState({ ...idle, jobs, ask, done, call }).id).toBe("record");
    expect(barState({ ...idle, jobs, ask, voice: "listening" }).id).toBe("listen");
  });

  it("lights more pixels the louder it gets, and only a thin line in silence", () => {
    const lit = (level: number) => {
      let n = 0;
      for (let c = 0; c < 17; c++) for (let r = 0; r < 7; r++) if (wave(c, r, 17, 7, 1, level) === 1) n++;
      return n;
    };
    expect(lit(0)).toBeLessThanOrEqual(17);
    for (const [quiet, loud] of [[0.1, 0.4], [0.4, 0.8], [0.8, 1]]) expect(lit(loud)).toBeGreaterThan(lit(quiet));
    expect(wave(3, 0, 17, 7, 1, 0)).toBeCloseTo(0.1);
  });

  it("puts the notice before the work list, and counts what the page says needs the owner", () => {
    const rows = [
      { id: "job:b", state: "needs_you", source: "job", title: "Parser", question: "Remove it?", asks: true },
      { id: "job:a", state: "needs_you", source: "job", title: "Login", question: "Ship it?", asks: true },
      { id: "session:c", state: "needs_you", source: "session", question: "Carry on?", resume: "claude --resume c", dir: "/x" },
    ];
    const offer = { kind: "job", label: "Draft it", goal: "draft", dir: "/x" };
    const parts = [{ text: "The login fix can ship", tier: "now", item: "job:a", replies: ["Ship"], offer }, { text: "The old parser can go", tier: "now", item: "job:b", replies: null, offer: null }, { text: "The rename can go on", tier: "now", item: "session:c", replies: null, offer: null }];
    const notice = { title: "Brief", body: "", place: "", id: "", kind: "brief", actions: [{ key: "default", label: "Open" }] };
    const boxes = [["job:a", "job:b"], ["job:b"], ["session:c"], []].map((ids) => {
      const page = { lead: "Two things.", parts, needs: ids };
      return boxModel({ running: 0, page, needs: needs(rows, page) });
    });
    expect(boxModel({ running: 0, page: { lead: "", parts, needs: ["job:a"] }, needs: [], notice }).question?.need).toBeUndefined();
    expect(boxes.map((b) => [b.lead, b.question?.text, b.question?.asked, b.question?.replies.map((r) => r.label)])).toEqual([
      ["Two need you.", "The login fix can ship", "Ship it?", ["Ship", "Not now"]],
      ["", "The old parser can go", "Remove it?", ["Not now"]],
      ["", "The rename can go on", "Carry on?", ["Not now", "Open it"]],
      ["The login fix can ship", undefined, undefined, undefined],
    ]);
    expect([boxes[1].answers, boxes[2].answers, boxes[3].step]).toEqual([true, false, { item: "job:a", stage: { at: "offer", label: "Draft it", goal: "draft" } }]);
  });

  it("can be stopped on the pill while a voice session is live", () => {
    const el = document.createElement("div");
    el.innerHTML = `<canvas></canvas><div class="say"></div>`;
    const bar = createBar(el, () => undefined, true);
    bar.show({ ...idle, voice: "listening", notice: true });
    expect([el.dataset.state, el.querySelector(".stop")?.getAttribute("aria-label")]).toEqual(["listen", "Stop voice"]);
    bar.show({ ...idle, thinking: true });
    expect(el.querySelector(".stop")).toBeNull();
  });

  it("books no frame for a failed job alone", () => {
    vi.useFakeTimers();
    const el = document.createElement("div");
    el.innerHTML = `<canvas></canvas><div class="say"></div>`;
    const bar = createBar(el, () => undefined, false);
    bar.show({ ...idle, jobs: [{ id: "a", state: "failed", moves: 1 }] });
    expect(vi.getTimerCount()).toBe(0);
    bar.show({ ...idle, jobs: [{ id: "a", state: "failed", moves: 1 }, { id: "b", state: "stuck", moves: 1 }] });
    expect(vi.getTimerCount()).toBe(0);
    bar.show({ ...idle, jobs: [{ id: "a", state: "running", moves: 1 }] });
    expect(vi.getTimerCount()).toBe(1);
    vi.useRealTimers();
  });

  it("stays in June's picture of the screen unless it shows words or the box is open", () => {
    expect(leavesPicture(false, "")).toBe(false);
    expect(leavesPicture(false, "  ")).toBe(false);
    expect(leavesPicture(false, "Ship the login fix?")).toBe(true);
    expect(leavesPicture(true, "")).toBe(true);
    // Only the states that carry words give the pill any; the resting line never does.
    const el = document.createElement("div");
    el.innerHTML = `<canvas></canvas><div class="say"></div>`;
    const bar = createBar(el, () => undefined, true);
    const words = () => el.querySelector(".say")?.textContent ?? "";
    bar.show(idle);
    expect(leavesPicture(false, words())).toBe(false);
    bar.show({ ...idle, ready: true });
    expect(leavesPicture(false, words())).toBe(false);
    bar.show({ ...idle, notice: true, words: "Brief is ready" });
    expect(leavesPicture(false, words())).toBe(true);
    // A pill with only a button or a clock on it has text too.
    bar.show({ ...idle, back: true });
    expect(leavesPicture(false, words())).toBe(true);
    bar.show({ ...idle, call: { name: "", startedAt: Date.now() } });
    expect(leavesPicture(false, words())).toBe(true);
  });

  it("moves the resting line in passes with a still pause between them, on one timer, and only while it can be seen resting", () => {
    vi.useFakeTimers();
    const random = vi.spyOn(Math, "random").mockReturnValue(0.5);
    const pauseMs = (PAUSE_MS[0] + PAUSE_MS[1]) / 2;
    const el = document.createElement("div");
    el.innerHTML = `<canvas></canvas><div class="say"></div>`;
    const frames = vi.spyOn(el.querySelector("canvas")!, "getContext");
    const bar = createBar(el, () => undefined, false);
    bar.show(idle);
    // The pass is drawn, and then nothing is for the pause, and being shown again in the middle of it does not start it over.
    vi.advanceTimersByTime(PASS_MS + 200);
    const drawn = frames.mock.calls.length;
    // One frame for each step of the light, the level line after it, and no more.
    expect(drawn).toBeGreaterThanOrEqual(REST_STEPS);
    expect(drawn).toBeLessThanOrEqual(REST_STEPS + 2);
    vi.advanceTimersByTime(pauseMs / 2);
    expect(frames.mock.calls.length).toBe(drawn);
    bar.show(idle);
    const shown = frames.mock.calls.length;
    vi.advanceTimersByTime(pauseMs / 2 + 200);
    expect(frames.mock.calls.length).toBeGreaterThan(shown);
    // Through three more passes and their pauses there is never more than one timer.
    for (let ms = 0; ms < 3 * (PASS_MS + pauseMs); ms += 50) {
      vi.advanceTimersByTime(50);
      expect(vi.getTimerCount()).toBe(1);
    }
    // Off the screen, in another state and for a reader who asked for less motion nothing is booked, and it starts again when it is back.
    document.body.classList.add("away");
    bar.show(idle);
    expect(vi.getTimerCount()).toBe(0);
    document.body.classList.remove("away");
    bar.show(idle);
    expect(vi.getTimerCount()).toBe(1);
    bar.show({ ...idle, jobs: [{ id: "a", state: "failed", moves: 1 }] });
    expect(vi.getTimerCount()).toBe(0);
    const still = createBar(el, () => undefined, true);
    still.show(idle);
    vi.advanceTimersByTime(60_000);
    expect(vi.getTimerCount()).toBe(0);
    random.mockRestore();
    vi.useRealTimers();
  });

  it("keeps the newest words of a long reply, whole", () => {
    const reply = Array.from({ length: 60 }, (_, i) => `word${i}`).join(" ");
    expect(latestWords("short")).toBe("short");
    expect(latestWords(reply).startsWith("…word")).toBe(true);
    expect(reply.endsWith(latestWords(reply).slice(1))).toBe(true);
  });

  it("writes a running time as minutes and seconds", () => {
    expect(elapsed(760_400)).toBe("12:40");
    expect(elapsed(-5)).toBe("0:00");
  });
});

describe("a question asked in the box", () => {
  const talk = { q: "What is on my screen?", doing: "Reading the screen", a: "", failed: false, detail: "", sources: [], spend: "" };
  const facts = { needs: [], running: 0 };
  it("counts a notice that waits on top of what June's page says needs the owner", () => {
    const rows = ["job:0", "job:1", "job:2"].map((id) => ({ id, state: "needs_you", source: "job", asks: true }));
    // The third has no line of June's, so it is neither listed nor counted.
    const page = { lead: "", bar: "", needs: rows.map((r) => r.id), parts: rows.slice(0, 2).map((r) => ({ item: r.id, tier: "now", text: "A line", replies: null, offer: null })) };
    expect(boxModel({ ...facts, needs: needs(rows, page), page, talk, held: 1 }).waiting).toBe("Three need you");
  });
  it("is answered in the box, with no mark for a step that failed on the way", async () => {
    const { boxHtml } = await import("./box-view");
    const thinking = boxHtml(boxModel({ ...facts, talk }));
    expect(thinking).toContain("Reading the screen");
    const answered = boxHtml(boxModel({ ...facts, talk: { ...talk, a: "A **spreadsheet**." } }));
    expect(answered).toContain("<b>spreadsheet</b>");
    expect(answered).not.toMatch(/fail|Try again|✗|✓/i);
    expect(answered).toContain("Ask a follow-up");
  });
  it("names each source once", async () => {
    const { boxHtml } = await import("./box-view");
    const source = (title: string) => ({ title, meta: "", body: "" });
    const html = boxHtml(boxModel({ ...facts, talk: { ...talk, a: "Done.", sources: ["note", "note", "diary", "note"].map(source) } }));
    expect(html).toContain("<summary dir=\"auto\">From note, diary</summary>");
  });
  it("says so in one sentence with a way to try again only when the whole question failed", async () => {
    const { boxHtml } = await import("./box-view");
    const html = boxHtml(boxModel({ ...facts, talk: { ...talk, a: "No model answered.", failed: true } }));
    expect(html).toContain("June could not answer that.");
    expect(html).toContain("No model answered.");
    expect(html).toContain("data-retry");
  });
});
