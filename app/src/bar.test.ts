import { describe, expect, it } from "vitest";
import { barState, elapsed, latestWords, waveDot, type BarInput } from "./bar";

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
    expect(barState({ call, done: true, voice: "speaking", notice: true }).id).toBe("notice");
  });

  it("never lets a job or a question hide a call or a voice session", () => {
    const jobs = [{ id: "a", state: "running" as const, moves: 1 }];
    const ask = { id: "job:a", title: "", question: "?", dir: "" };
    expect(barState({ ...idle, jobs }).id).toBe("jobs");
    expect(barState({ ...idle, jobs, ask }).id).toBe("ask");
    for (const done of [false, true]) expect(barState({ ...idle, jobs, ask, done, call }).id).toBe("record");
    expect(barState({ ...idle, jobs, ask, voice: "listening" }).id).toBe("listen");
  });

  it("lights more dots the louder it gets, and only a dim thread in silence", () => {
    const lit = (level: number) => {
      let n = 0;
      for (let c = 0; c < 26; c++) for (let r = 0; r < 7; r++) if (waveDot(c, 26, r, 7, level, 1) === 1) n++;
      return n;
    };
    expect(lit(0)).toBeLessThanOrEqual(26);
    for (const [quiet, loud] of [[0.05, 0.2], [0.2, 0.6], [0.6, 1]]) expect(lit(loud)).toBeGreaterThan(lit(quiet));
    expect(waveDot(3, 26, 0, 7, 0, 1)).toBeLessThan(0.1);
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
