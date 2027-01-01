/** @vitest-environment jsdom */
import { fireEvent } from "@testing-library/dom";
// Loaded here so that it keeps the real clock.
import { flushSync } from "react-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { WorkRow } from "../barwork";
import type { DaemonEvent, Notice } from "../shared/wire";
import type { MonitorLike } from "../winplace";
import type { Shell } from "./shell";

window.matchMedia ||= ((media: string) => ({ matches: false, media, addEventListener: () => {} })) as never;
/** Tells the surface that what is on it has a new size. */
let resized = () => {};
vi.stubGlobal("ResizeObserver", class { constructor(run: () => void) { resized = run; } observe() {} disconnect() {} });

// The daemon is the one thing stood in for: it answers the probe, has no work, and never answers a question unless a test says so.
vi.mock("../daemon", () => ({
  DictationRefused: class extends Error {},
  setPort: vi.fn(), setToken: vi.fn(), events: vi.fn(), codeStart: vi.fn(), jobStop: vi.fn(), actPauseResume: vi.fn(), meetingStop: vi.fn(), voiceStop: vi.fn(async () => true),
  probe: vi.fn(async () => true),
  canTalk: vi.fn(async () => true),
  context: vi.fn(async () => null),
  presence: vi.fn(async (): Promise<{ idle_ms: number; full_screen: boolean } | null> => ({ idle_ms: 9000, full_screen: false })),
  meetingLive: vi.fn(async () => null),
  voiceStatus: vi.fn(async () => null),
  voiceTypingState: vi.fn(async () => "installed"),
  startDictation: vi.fn(async () => "d1"),
  stopDictation: vi.fn(async () => "a few words"),
  workList: vi.fn(async () => null),
  workRecent: vi.fn(async (): Promise<{ says: string; turns: string } | null> => null),
  draftPress: vi.fn(async (_id: string, _act: string, reply = "") => reply),
  jobAnswer: vi.fn(async () => true),
  ask: vi.fn(() => new Promise(() => {})),
  voiceStart: vi.fn(async () => "v1"),
  actStart: vi.fn(() => new Promise(() => {})),
  post: vi.fn(async () => new Response(null, { status: 204 })),
}));

/** One thing that needs the owner, as GET /work gives it. */
const row = (id: string, question: string, over: Partial<WorkRow> = {}): WorkRow => ({ id, title: id.split(":")[1], question, dir: "", state: "needs_you", source: id.split(":")[0], asks: true, ...over });
/** The work list with a line of June's for each row, all of which wait in this order. */
const paged = (items: WorkRow[], replies: string[] | null = null) => ({ headline: { ask: null }, items, page: { lead: "", needs: items.map((i) => i.id), parts: items.map((i) => ({ item: i.id, tier: "now", text: i.question ?? "", replies, offer: null })) } });

const all = (selector: string) => [...document.querySelectorAll<HTMLElement>(selector)];
const one = (selector: string) => document.querySelector<HTMLElement>(selector);
const button = (name: string) => all("button").find((b) => b.textContent === name || b.getAttribute("aria-label") === name) as HTMLButtonElement | undefined;
const press = (name: string) => {
  const b = button(name);
  if (!b) throw new Error(`no button ${name} among ${all("button").map((x) => x.textContent)}`);
  flushSync(() => b.click());
};
const field = () => one("#line textarea") as HTMLTextAreaElement;
const line = () => one("#line, #talk")?.dataset.state;
const words = () => one("#line .words, #line [data-call] > span:first-child, #talk .says")?.textContent;
/** What a screen reader is told of the closed pill, which its dots say alone. */
const said = () => one("#line .sr")?.textContent;
/** The pictures the dots show. */
const pictures = () => all("canvas[data-px]").map((c) => c.dataset.px);
const head = () => one("#more h1")?.textContent;
const more = () => one("#more")?.textContent ?? "";
const isOpen = () => one("#surface")?.dataset.open === "true";
/** Where the desktop says the pointer is: away from the bar, or on it, which has no size here and stands in its window's corner. */
const [AWAY, ON] = [{ x: 960, y: 900 }, { x: 700, y: 32 }];
let real = AWAY;
const pointer = (type: "pointerenter" | "pointerleave") => (real = type === "pointerenter" ? ON : AWAY) && flushSync(() => (type === "pointerenter" ? fireEvent.pointerOver : fireEvent.pointerOut)(one("#surface")!));
const type = (text: string) => fireEvent.input(field(), { target: { value: text } });
const enter = (over = {}) => fireEvent.keyDown(field(), { key: "Enter", ...over });
/** Lets time pass, with everything that follows from it. React draws on the real clock. */
const go = async (ms = 0) => {
  const settle = async () => {
    for (let i = 0; i < 4; i++) await vi.advanceTimersByTimeAsync(0).then(() => new Promise((r) => setImmediate(r)));
  };
  await settle();
  if (!ms) return;
  await vi.advanceTimersByTimeAsync(ms);
  await settle();
};
/** Longer than a press is ignored after something else came up. */
const SETTLED = 450;

let end = () => {};
afterEach(() => {
  end();
  vi.useRealTimers();
  document.body.removeAttribute("style");
});

/** Draws the bar with a shell that notes what it is asked to do. */
async function bar({ list = [], replies = null, passes = true, shell: over = {}, stored = {} }: { list?: WorkRow[]; replies?: string[] | null; passes?: boolean; shell?: Partial<Shell>; stored?: Record<string, string> } = {}) {
  vi.resetModules();
  // Every stand-in answers as it is written above again.
  vi.resetAllMocks();
  localStorage.clear();
  Object.entries(stored).forEach(([key, value]) => localStorage.setItem(key, value));
  document.body.innerHTML = `<div id="root"></div>`;
  const daemon = vi.mocked(await import("../daemon"));
  const listed = (rows: WorkRow[], says: string[] | null = replies) => daemon.workList.mockResolvedValue(paged(rows, says) as never);
  listed(list);
  const did: string[] = [];
  let emit: (ev: DaemonEvent) => void = () => {};
  let toggle = () => {};
  let leave = () => {};
  let conceal: (hiding: boolean) => void = () => {};
  let visible = false;
  real = AWAY;
  const screen: MonitorLike = { position: { x: 0, y: 0 }, size: { width: 1920, height: 1080 }, workArea: { position: { x: 0, y: 32 }, size: { width: 1920, height: 1048 } }, scaleFactor: 1 };
  const shell: Shell = {
    win: {
      isVisible: async () => visible,
      show: async () => void ((visible = true), did.push("show")),
      hide: async () => void ((visible = false), did.push("hide")),
      setPosition: async (p) => void did.push(`at ${p.x},${p.y}`),
      setSize: async (s) => void did.push(`size ${s.width}x${s.height}`),
      scaleFactor: async () => 1,
    },
    raise: async () => void did.push("raise"),
    release: async () => void did.push("release"),
    onToggle: (run) => (toggle = run),
    onLeft: (run) => (leave = run),
    onConceal: (run) => (conceal = run),
    onDaemonEvent: (run) => (emit = run),
    pointer: async () => real,
    bar: { monitor: async () => screen, clickable: async () => passes },
    ...over,
  };
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "Date"] });
  const { start, store } = await import("./main");
  end = start(shell);
  await go();
  const send = (ev: Partial<DaemonEvent>) => flushSync(() => emit({ id: "", ...ev } as DaemonEvent));
  return {
    daemon, store, did, listed, send, leave: () => leave(), conceal: (hiding: boolean) => conceal(hiding),
    hotkey: async () => (toggle(), go()),
    /** Tells that the work list changed, and what it is now. */
    work: async (rows?: WorkRow[], says?: string[] | null) => {
      if (rows) listed(rows, says);
      send({ type: "work", detail: JSON.stringify({ ask: null }) });
      await go();
    },
    code: (id: string, state: string, goal = `Job ${id}`, last?: string) => send({ type: "code", detail: JSON.stringify({ id, state, goal, last }) }),
    notice: (title: string, over: Partial<Notice> = {}) => send({ type: "notice", notice: { title, body: "", place: "", id: "", kind: "brief", ...over } }),
    ask: async (text: string) => (type(text), enter(), go()),
    voice: (ev: Partial<DaemonEvent>) => send({ id: "v1", ...ev }),
  };
}

describe("who gets the words", () => {
  it("is June, whatever card is in front, with what the card is about", async () => {
    const { daemon, hotkey } = await bar({ list: [row("job:login", "Ship it?"), row("session:tide", "Merge it?", { say: true })], replies: ["Ship"] });
    await hotkey();
    expect([head(), field().placeholder, button("Shift+Space to talk")?.tabIndex]).toEqual(["Ship it?", "Ask or tell June", -1]);
    type("when does the oven arrive?");
    expect(button("Enter sends to June")).toBeDefined();
    enter();
    await go(5000);
    expect(daemon.ask).toHaveBeenCalledExactlyOnceWith("when does the oven arrive?", "", undefined, expect.stringContaining("Item: job:login"), "job:login", "Ship it?");
    expect(daemon.jobAnswer).not.toHaveBeenCalled();
    expect(daemon.post.mock.calls.filter(([path]) => /say|answer|allow/.test(path))).toEqual([]);
    expect([field().value, one(".q")?.textContent]).toEqual(["", "when does the oven arrive?"]);
  });

  it("is a card only after its Answer in words, which the line says at both ends, and nothing goes for three seconds", async () => {
    const { daemon, hotkey } = await bar({ list: [row("job:login", "Ship <it>?")], replies: ["Ship"] });
    await hotkey();
    expect(all("#more .row button").map((b) => b.textContent)).toEqual(["Ship", "Answer in words", "Not now"]);
    press("Answer in words");
    await go();
    expect([one(".to")?.textContent, field().placeholder, field().getAttribute("aria-label"), document.activeElement === field()]).toEqual(["To login:", "Your reply, or Esc for June", "To login", true]);
    expect(all("#more .row button")).toEqual([]);
    type("after lunch");
    expect(button("Enter sends")).toBeDefined();
    enter();
    await go(2900);
    expect([isOpen(), line(), said()]).toEqual([false, "sending", "Sending to login: after lunch"]);
    expect(daemon.jobAnswer).not.toHaveBeenCalled();
    await go(200);
    expect(daemon.jobAnswer.mock.calls).toEqual([["login", "after lunch", "Ship <it>?"]]);
    expect(button("Undo")).toBeUndefined();
    await go(9000);
    expect(daemon.jobAnswer).toHaveBeenCalledTimes(1);
    expect(daemon.ask).not.toHaveBeenCalled();
  });

  it("is June again after Escape or Backspace on an empty line, with the bar still open", async () => {
    const { daemon, hotkey } = await bar({ list: [row("job:login", "Ship it?")] });
    await hotkey();
    for (const key of ["Escape", "Backspace"]) {
      press("Answer in words");
      await go();
      expect(one(".to")).not.toBeNull();
      fireEvent.keyDown(field(), { key });
      await go();
      expect([one(".to"), isOpen(), field().placeholder]).toEqual([null, true, "Ask or tell June"]);
    }
    // Backspace that takes a letter away is only that.
    press("Answer in words");
    type("n");
    fireEvent.keyDown(field(), { key: "Backspace" });
    expect(one(".to")).not.toBeNull();
    // Ctrl+Enter asks June in a fresh conversation, whoever the line is for.
    enter({ ctrlKey: true });
    await go(4000);
    expect([daemon.ask.mock.calls.length, daemon.jobAnswer.mock.calls.length]).toEqual([1, 0]);
  });

  it("gives typed words back to the line with Undo, for the same person, and sends nothing", async () => {
    const { daemon, hotkey } = await bar({ list: [row("job:login", "Ship it?")] });
    await hotkey();
    press("Answer in words");
    type("yes");
    enter();
    await go(1000);
    press("Undo");
    await go(9000);
    expect(daemon.jobAnswer).not.toHaveBeenCalled();
    expect([isOpen(), field().value, one(".to")?.textContent, head()]).toEqual([true, "yes", "To login:", "Ship it?"]);
  });

  it("is taken back from the moment Undo is pressed down, however and wherever that press ends", async () => {
    const { daemon, hotkey } = await bar({ list: [row("job:a", "Ship it?")], replies: ["Ship"] });
    const undo = () => button("Undo")!;
    const mouse = (over: () => void) => [() => fireEvent.pointerDown(undo(), { button: 0 }), over] as const;
    for (const [down, up] of [
      mouse(() => (fireEvent.pointerUp(undo(), { button: 0 }), fireEvent.click(undo()))),
      mouse(() => fireEvent.pointerUp(document.body, { button: 0 })),
      mouse(() => fireEvent.pointerCancel(document.body)),
      mouse(() => fireEvent.blur(window)),
      [() => fireEvent.keyDown(undo(), { key: " " }), () => fireEvent.click(undo())],
      [() => fireEvent.keyDown(undo(), { key: " " }), () => fireEvent.focusOut(undo())],
    ] as const) {
      if (!isOpen()) await hotkey();
      await go(SETTLED);
      if (!one(".to")) press("Answer in words");
      type("yes");
      enter();
      await go(2900);
      down();
      await go(5000);
      expect(line()).toBe("sending");
      up();
      await go(100);
      if (!isOpen()) await hotkey();
      expect([field().value, one(".to")?.textContent]).toEqual(["yes", "To a:"]);
      // An Enter still held down from the button does not send it again.
      enter({ repeat: true });
      await go(4000);
      expect([line(), daemon.jobAnswer.mock.calls.length]).toEqual(["open", 0]);
    }
  });

  it("sends nothing when what it was for has gone, and the words stay on the line", async () => {
    const { daemon, hotkey, work } = await bar({ list: [row("job:a", "Ship A?"), row("job:b", "Ship B?")] });
    await hotkey();
    press("Answer in words");
    type("yes");
    await work([row("job:b", "Ship B?")]);
    // The words are still for A while they are typed, and the line and the question say so.
    expect([one(".to")?.textContent, head()]).toEqual(["To a:", "Ship A?"]);
    // However often Enter is pressed, words for A never go to June or to B.
    for (let i = 0; i < 2; i++) {
      enter();
      await go(4000);
      expect([daemon.jobAnswer.mock.calls, daemon.ask.mock.calls]).toEqual([[], []]);
      expect(more()).toContain("a is not waiting for this any more, so nothing was sent.");
      expect([field().value, one(".to")?.textContent, head()]).toEqual(["yes", "To a:", "Ship A?"]);
    }
    // Escape clears them first and gives the line back after that, so they are never left there for June.
    const after = [];
    for (let i = 0; i < 3; i++) {
      fireEvent.keyDown(field(), { key: "Escape" });
      await go();
      after.push([field()?.value, one(".to")?.textContent, isOpen()]);
    }
    expect(after).toEqual([["", "To a:", true], ["", undefined, true], [undefined, undefined, false]]);
  });

  it.each(["job:a", "session:a"])("sends nothing when another question stands there by now, until the words are given to that one (%s)", async (id) => {
    const { daemon, hotkey, work } = await bar({ list: [row(id, "Tabs or commas?", { say: true })] });
    const went = () => [daemon.jobAnswer.mock.calls.length, daemon.post.mock.calls.filter(([p]) => p.includes("say")).length];
    await hotkey();
    press("Answer in words");
    type("tabs");
    await work([row(id, "With a header line?", { say: true })]);
    enter();
    await go(4000);
    expect([went(), isOpen(), field().value, one(".to")?.textContent, one("[role=alert]")?.textContent]).toEqual([[0, 0], true, "tabs", "To a:", "a is not asking that any more, so nothing was sent."]);
    press("Answer in words");
    enter();
    await go(4000);
    expect(went()).toEqual(id === "job:a" ? [1, 0] : [0, 1]);
  });

  it("sends the answer with the question the owner saw, and does not offer it again for another", async () => {
    const { daemon, hotkey, work } = await bar({ list: [row("job:a", "Tabs or commas?")] });
    await hotkey();
    press("Answer in words");
    type("tabs");
    enter();
    await go(1000);
    await work([row("job:a", "With a header line?")]);
    daemon.jobAnswer.mockResolvedValue(false);
    await go(2100);
    expect(daemon.jobAnswer.mock.calls).toEqual([["a", "tabs", "Tabs or commas?"]]);
    // The words are not lost.
    await hotkey();
    expect([one(".trouble")?.textContent, button("Try again")]).toEqual(["a is not asking that any more, so nothing was sent.tabsPut away", undefined]);
  });

  it("keeps words that did not go, sends them once more with Try again, and never glues them to the next", async () => {
    const { daemon, hotkey, listed } = await bar({ list: [row("job:a", "Ship it?")] });
    daemon.jobAnswer.mockResolvedValueOnce(false);
    await hotkey();
    press("Answer in words");
    type("yes");
    enter();
    await go(3100);
    expect(words()).toBe("Could not send to a.");
    await hotkey();
    expect(field().value).toBe("");
    press("Try again");
    listed([]);
    await go(3100);
    expect(daemon.jobAnswer.mock.calls).toEqual([["a", "yes", "Ship it?"], ["a", "yes", "Ship it?"]]);
    expect(words()).toBe("Sent to a: yes");
  });

  it("stays when it did not go, whatever else is done here, until the owner puts it away", async () => {
    const { daemon, hotkey, work, ask } = await bar({ list: [row("job:a", "Ship A?"), row("job:b", "Ship B?")], replies: ["Ship"] });
    daemon.jobAnswer.mockResolvedValueOnce(false).mockResolvedValueOnce(false);
    await hotkey();
    for (const text of ["not before noon", "after lunch"]) {
      press("Answer in words");
      type(text);
      enter();
      await go(3100);
      await hotkey();
      await go(SETTLED);
    }
    const kept = () => all(".trouble .mute").map((p) => p.textContent);
    expect(kept()).toEqual(["not before noon", "after lunch"]);
    fireEvent.keyDown(document.body, { key: "Escape" });
    for (const crossing of ["pointerenter", "pointerleave"] as const) {
      pointer(crossing);
      await go(1000);
    }
    expect(line()).toBe("trouble");
    await hotkey();
    press("Ship");
    await go(8000);
    await work([row("job:b", "Ship B?")]);
    await hotkey();
    await ask("anything else?");
    expect(kept()).toEqual(["not before noon", "after lunch"]);
    await go(SETTLED);
    press("Put away");
    expect(kept()).toEqual(["after lunch"]);
  });

  it("is said to be sent only once it was, and what June's end cut off is shown after it and never goes by itself", async () => {
    let { daemon, hotkey } = await bar({ list: [row("job:a", "Ship it?")] });
    const answer = async (text: string) => {
      await hotkey();
      press("Answer in words");
      type(text);
      enter();
      await go(1000);
    };
    const kept = () => ({ ...localStorage });
    const key = "june-unsent";
    await answer("taken back");
    expect([said(), kept()[key]]).toEqual(["Sending to a: taken back", expect.stringContaining("taken back")]);
    press("Undo");
    expect(kept()[key]).toBeUndefined();
    let arrive = (_: boolean) => {};
    daemon.jobAnswer.mockImplementationOnce(() => new Promise((done) => (arrive = done)));
    enter();
    await go(1000);
    const held = kept();
    await go(3000);
    // It has left and June has not said yet whether it arrived, so nothing can be taken back.
    expect([said(), button("Undo")]).toEqual(["Sending to a: taken back", undefined]);
    const left = kept();
    arrive(true);
    await go();
    expect([words(), kept()[key]]).toEqual(["Sent to a: taken back", undefined]);
    end();
    vi.useRealTimers();

    ({ daemon, hotkey } = await bar({ stored: left }));
    await go(9000);
    expect([daemon.jobAnswer.mock.calls.length, words(), button("Try again")]).toEqual([0, "June closed while sending to a. Look there before you send it again.", undefined]);
    end();
    vi.useRealTimers();

    ({ daemon, hotkey } = await bar({ stored: held }));
    await go(9000);
    expect([daemon.jobAnswer.mock.calls.length, words()]).toEqual([0, "Not sent to a, since June closed first."]);
    press("Try again");
    await go(3100);
    expect(daemon.jobAnswer.mock.calls).toEqual([["a", "taken back", "Ship it?"]]);
    expect(kept()[key]).toBeUndefined();
  });

  it("says why a session did not take an answer, and nothing about trying again when that is unknown", async () => {
    const { daemon, hotkey } = await bar({ list: [row("session:tide", "Merge it?", { say: true, asks: false })], replies: ["Merge"] });
    daemon.post.mockImplementation(async (path) => (path.endsWith("/say") ? new Response("", { status: 500 }) : new Response(null, { status: 204 })));
    await hotkey();
    press("Merge");
    await go(3100);
    expect(daemon.post.mock.calls.filter(([p]) => p.endsWith("/say"))).toEqual([["/work/session%3Atide/say", { text: "Merge", question: "Merge it?" }]]);
    expect([words(), button("Try again")]).toEqual(["tide: Look at the session before you send it again.", undefined]);
  });

  it("is the step in front when it lacks something, and June runs it again with them", async () => {
    const { daemon, hotkey } = await bar();
    daemon.workList.mockResolvedValue({ headline: { ask: null }, items: [], page: { lead: "", needs: [], parts: [{ item: "owed:1", tier: "next", text: "Price", ready: { label: "Write to Olu", text: "", note: "Give me the price.", at: "" } }] } } as never);
    daemon.post.mockResolvedValue(new Response(null, { status: 202 }));
    await hotkey();
    press("Answer in words");
    await go();
    expect([one(".to")?.textContent, field().placeholder]).toEqual(["To June:", "Tell June what is missing"]);
    type("40 a head");
    enter();
    await go();
    expect(daemon.post).toHaveBeenCalledWith("/work/owed%3A1/step", { label: "Write to Olu", told: "40 a head" });
    expect(daemon.ask).not.toHaveBeenCalled();
  });
});

describe("the window", () => {
  it("comes up and is raised without waiting for the daemon", async () => {
    const { daemon, did, hotkey } = await bar({ passes: false });
    daemon.probe.mockReturnValue(new Promise(() => {}));
    did.length = 0;
    await hotkey();
    expect(did).toContain("raise");
    expect(did.indexOf("show")).toBeLessThan(did.indexOf("raise"));
  });

  it("is placed once where clicks pass, ends where the presses say, and steps out of June's picture only with something to read", async () => {
    const { did, hotkey, conceal } = await bar();
    const { REVEAL_MS } = await import("./shell");
    const once = ["size 520x1048", "at 700,32", "show"];
    expect(did).toEqual(once);
    const hidden = () => document.body.style.opacity === "0";
    conceal(true);
    expect(hidden()).toBe(false);
    for (let i = 0; i < 51; i++) void hotkey();
    await go();
    // It opened while the picture was still being taken, so it left at once.
    expect([isOpen(), hidden()]).toEqual([true, true]);
    conceal(false);
    expect(hidden()).toBe(false);
    // A picture whose end is never told lets the bar come back by itself.
    conceal(true);
    await go(REVEAL_MS - 1);
    expect(hidden()).toBe(true);
    await go(1);
    expect(hidden()).toBe(false);
    await hotkey();
    expect([isOpen(), did.includes("release")]).toEqual([false, true]);
    expect(did.filter((d) => d !== "raise" && d !== "release")).toEqual(once);
  });

  it("limits the bar's height only where the window does not take its size from the bar", async () => {
    await bar({ passes: true });
    expect(document.body.hasAttribute("data-tall")).toBe(true);
    end();
    await bar({ passes: false });
    expect(document.body.hasAttribute("data-tall")).toBe(false);
  });

  it("offers the way back after a session was opened, beside what waits, until it is used", async () => {
    const went: string[] = [];
    const { daemon, hotkey, work } = await bar({ list: [row("session:a", "Merge it?", { asks: false, resume: "claude --resume a", dir: "/code/tide" })], shell: { remember: async () => went.push("remember") > 0, back: async () => void went.push("back") } });
    await hotkey();
    expect(more()).toContain("June cannot reach this session.");
    expect(more()).not.toContain("once it ends");
    await work([row("session:a", "Merge it?", { asks: false, say_later: true, resume: "claude --resume a", dir: "/code/tide" })]);
    await go(SETTLED);
    expect(more()).toContain("June cannot reach this session. You can answer from here once it ends.");
    press("Open it");
    daemon.workList.mockResolvedValue(paged([]) as never);
    await go();
    await hotkey();
    // The window to go back to is noted before the terminal comes up.
    expect(went).toEqual(["remember"]);
    await work([row("job:n", "Tabs?", { asks: false })]);
    expect(line()).toBe("waits");
    expect(isOpen()).toBe(false);
  });

  it.each([404, 409, 500, 0])("shows the session's turns as plain text on its card when opening it ends in %s", async (status) => {
    const { daemon, hotkey } = await bar({ list: [row("session:a", "Merge it?", { asks: false, say: true, resume: "claude --resume a", dir: "/code/tide" })] });
    daemon.post.mockResolvedValueOnce(status ? new Response("no", { status }) : (null as never));
    daemon.workRecent.mockResolvedValueOnce({ says: "It is running in a terminal in /code/tide.", turns: "claude:\n<b>Merge it?</b>" });
    await hotkey();
    press("Open it");
    await go();
    expect(one(".card")?.textContent).toContain("It is running in a terminal in /code/tide.");
    expect(one(".card .made")?.textContent).toBe("claude:\n<b>Merge it?</b>");
    expect(one(".card .made b")).toBeNull();
    expect(one(".card")?.textContent).toContain("Answer in words");
  });
});

describe("the daemon", () => {
  it("counts as up through one missed probe, and then the line says that June stopped and keeps the words", async () => {
    const { daemon, hotkey } = await bar();
    daemon.probe.mockResolvedValue(false);
    await hotkey();
    expect(field().placeholder).toBe("Ask or tell June");
    await hotkey();
    await hotkey();
    expect(field().placeholder).toBe("June stopped.");
    type("what is on my screen");
    enter();
    await go();
    expect([field().value, daemon.ask.mock.calls.length]).toEqual(["what is on my screen", 0]);
    await hotkey();
    expect([line(), words()]).toEqual(["down", "June stopped."]);
    // It is back without anybody asking.
    daemon.probe.mockResolvedValue(true);
    await go(15000);
    expect(line()).toBe("rest");
  });

  it("gives a question the screen as it is then, once it has been read", async () => {
    const { daemon, hotkey, ask, send } = await bar();
    daemon.ask.mockResolvedValue({ id: "q", conversationId: "1" });
    await hotkey();
    let land: (now: { app: string; title: string; text: string }) => void = () => {};
    daemon.context.mockReturnValueOnce(new Promise((r) => (land = r)));
    await ask("when is this due");
    expect(daemon.ask).not.toHaveBeenCalled();
    land({ app: "Reader", title: "Rye two", text: "Mix the flour" });
    await go();
    const done = () => (send({ id: "q", type: "answer", text: "Yes." }), send({ id: "q", type: "done" }));
    done();
    daemon.context.mockResolvedValue({ app: "Editor", title: "list.txt", text: "" });
    await ask("and this");
    done();
    daemon.context.mockResolvedValue(null);
    await ask("yes do that");
    expect(daemon.ask.mock.calls.map((c) => [c[1], c[2]])).toEqual([["Reader · Rye two\nMix the flour", undefined], ["Editor · list.txt", "1"], ["", "1"]]);
    // What stood in front goes with the first question only.
    expect(daemon.ask.mock.calls.map((c) => c[3] !== "")).toEqual([true, false, false]);
  });

  it("answers a question only with the events of its own ask, also those that came before it was named", async () => {
    const { daemon, hotkey, ask, send } = await bar();
    daemon.ask.mockResolvedValueOnce({ id: "a1", conversationId: "" });
    await hotkey();
    await ask("what is on my screen");
    send({ id: "a1", type: "error", text: "no model" });
    await go();
    // The line is empty again after a failure, and Try again asks the same words.
    expect([more().includes("June could not answer: no model"), field().value]).toEqual([true, ""]);
    let name: (r: { id: string; conversationId: string }) => void = () => {};
    daemon.ask.mockReturnValueOnce(new Promise((r) => (name = r)));
    await go(SETTLED);
    press("Try again");
    await go();
    expect(daemon.ask.mock.calls[1][0]).toBe("what is on my screen");
    send({ id: "a1", type: "error", text: "late news of the first" });
    send({ id: "a2", type: "answer", text: "A **spreadsheet**." });
    send({ id: "a2", type: "done" });
    name({ id: "a2", conversationId: "" });
    await go();
    expect(one(".ans")?.innerHTML).toContain("<b>spreadsheet</b>");
    expect(more()).not.toContain("could not answer");
  });

  it("does not let the late reply of an older question take the place of the newest", async () => {
    const { daemon, hotkey, ask, send } = await bar();
    let first: (r: { id: string; conversationId: string }) => void = () => {};
    daemon.ask.mockReturnValueOnce(new Promise((r) => (first = r))).mockResolvedValueOnce({ id: "b2", conversationId: "" });
    await hotkey();
    await ask("the first question");
    await ask("the second question");
    await go(SETTLED);
    press("Ask it now");
    first({ id: "b1", conversationId: "" });
    await go();
    send({ id: "b2", type: "answer", text: "The second answer." });
    send({ id: "b2", type: "done" });
    await go();
    expect(all(".ans").map((a) => a.textContent)).toEqual(["The next question was asked before June answered.", "The second answer."]);
  });

  it("answers questions in the order they were asked, and shows each until all are answered", async () => {
    const { daemon, hotkey, ask, send } = await bar();
    for (const id of ["1", "2", "3"]) daemon.ask.mockResolvedValueOnce({ id, conversationId: "7" });
    await hotkey();
    await ask("when does the oven arrive");
    await ask("is it friday");
    await ask("who is in today");
    type("half a fourth");
    const shown = () => all(".q").map((q) => q.textContent);
    expect([shown(), daemon.ask.mock.calls.length]).toEqual([["when does the oven arrive", "Next: is it friday", "Then: who is in today"], 1]);
    await hotkey();
    expect(words()).toContain("2 more to answer");
    const answer = async (id: string, text: string) => {
      send({ id, type: "answer", text });
      send({ id, type: "done" });
      await go();
    };
    await answer("1", "On Thursday.");
    await hotkey();
    expect([shown(), one(".ans")?.textContent, field().value]).toEqual([["when does the oven arrive", "is it friday", "Next: who is in today"], "On Thursday.", "half a fourth"]);
    send({ id: "2", type: "error", text: "no model" });
    await go();
    await answer("3", "Ravi.");
    expect(daemon.ask.mock.calls.map(([q]) => q)).toEqual(["when does the oven arrive", "is it friday", "who is in today"]);
    expect(all(".ans").map((a) => a.textContent)).toEqual(["On Thursday.", "June could not answer: no model", "Ravi."]);
    // One asked after they were all answered stands alone.
    await ask("and tomorrow");
    expect(shown()).toEqual(["and tomorrow"]);
  });
});

describe("a conversation on the bar", () => {
  it("stays while June thinks, waits on the closed line, and is over once its answer was read", async () => {
    const { hotkey, ask, send, work } = await bar();
    await hotkey();
    await ask("what is on my screen");
    expect(one(".doing")?.textContent).toBe("Thinking");
    pointer("pointerenter");
    pointer("pointerleave");
    await go(400);
    expect(isOpen()).toBe(true);
    await hotkey();
    send({ type: "tool", text: "look", detail: "" });
    expect([line(), words()]).toEqual(["thinking", "Looking at the screen"]);
    send({ type: "tool", text: "look", detail: "could not look", failed: true });
    send({ type: "answer", text: "A spreadsheet." });
    send({ type: "done" });
    // It comes before what was waiting already.
    await work([row("job:a", "Ship it?", { asks: false })]);
    expect(words()).toBe("June has your answer.");
    await work([]);
    await hotkey();
    expect(one(".ans")?.textContent).toBe("A spreadsheet.");
    expect(more()).not.toContain("could not look");
    await hotkey();
    expect(line()).toBe("rest");
    await hotkey();
    expect(one(".q")).toBeNull();
  });

  it("shows the steps and each source once, and goes on in the main window without giving the keyboard back", async () => {
    const { daemon, did, hotkey, ask, send } = await bar();
    daemon.ask.mockResolvedValue({ id: "q", conversationId: "7" });
    await hotkey();
    await ask("what is due");
    send({ id: "q", type: "tool", text: "query_memory", detail: `"rent"` });
    send({ id: "q", type: "tool", text: "query_memory", detail: "3 hits" });
    send({ id: "q", type: "answer", text: "Rent.", evidence: ["note", "note", "diary"].map((title) => ({ title, meta: "", body: "x <mark>y</mark>" })) });
    send({ id: "q", type: "done" });
    await go();
    expect(all("summary").map((s) => s.textContent)).toEqual(["What June did", "From note, diary"]);
    expect(more()).toContain("Searching memory for rent");
    expect(field().placeholder).toBe("Ask a follow-up");
    press("Continue in June");
    expect([isOpen(), did.includes("release"), JSON.parse(localStorage.getItem("june-open-at")!)]).toEqual([false, false, { place: "chats", id: "7" }]);
  });

  it("holds a notice behind it, counts it, and shows it when Done is pressed", async () => {
    const { hotkey, ask, send, notice } = await bar();
    await hotkey();
    await ask("what is on my screen");
    send({ type: "answer", text: "A spreadsheet." });
    send({ type: "done" });
    notice("The brief is ready");
    await go(SETTLED);
    expect(one(".ans")?.textContent).toBe("A spreadsheet.");
    const done = button("Done · 1 waiting")!;
    done.focus();
    done.click();
    await go();
    expect([head(), document.activeElement === field()]).toEqual(["The brief is ready", true]);
    // The second press of a double click lands on what moved under the pointer, and does nothing.
    press("Dismiss");
    await go();
    expect(head()).toBe("The brief is ready");
  });

  it("takes a question typed while a notice is up, and brings the notice back after it", async () => {
    const { hotkey, ask, send, notice } = await bar();
    await hotkey();
    notice("Water the plants");
    await go();
    expect(head()).toBe("Water the plants");
    // The mouse never gives a button the keyboard.
    expect(fireEvent.mouseDown(button("Done")!)).toBe(false);
    await ask("rename the banner");
    send({ type: "answer", text: "Renamed." });
    send({ type: "done" });
    await go(SETTLED);
    expect(more()).not.toContain("Water the plants");
    press("Done · 1 waiting");
    await go();
    expect(head()).toBe("Water the plants");
  });

  it("keeps the caret, an open fold and the answer's place when a list arrives", async () => {
    const { hotkey, ask, send, work } = await bar();
    await hotkey();
    await ask("what is on my screen");
    send({ type: "answer", text: "A spreadsheet.", evidence: [{ title: "Tide tables", meta: "Notes", body: "x" }] });
    send({ type: "done" });
    await go();
    field().focus();
    type("and the next");
    field().setSelectionRange(3, 3);
    const [fold, answer, was] = [one("details") as HTMLDetailsElement, one(".ans")!, field()];
    fold.open = true;
    answer.scrollTop = 40;
    await work([row("job:a", "Ship it?")]);
    expect([field() === was, field().value, field().selectionStart, document.activeElement === field()]).toEqual([true, "and the next", 3, true]);
    expect([one("details") === fold, fold.open, one(".ans")!.scrollTop]).toEqual([true, true, 40]);
  });
});

describe("what waits", () => {
  it("is a light in the closed pill, told to a screen reader in the daemon's order with one count", async () => {
    const stopped = row("job:x", "The export stopped", { asks: false });
    const { work, notice, hotkey } = await bar({ list: [row("session:nila", "Nila asks about the oven"), row("job:a", "Ship A?"), stopped] });
    // The pill itself has no words for it: it is the thread, and its light is amber.
    const says = () => [words(), said(), pictures().join()];
    expect(says()).toEqual([undefined, "Nila asks about the oven. 2 more", "rest"]);
    // It is news of now: a list that changed while the bar was closed is what it says.
    await work([row("job:b", "Ship B?", { asks: false })]);
    expect(says()).toEqual([undefined, "Ship B?", "rest"]);
    notice("Record it?", { actions: [{ key: "open", label: "Open it" }] });
    await go();
    expect(says()).toEqual([undefined, "Record it?", "rest"]);
    await hotkey();
    expect(one(".next")?.textContent).toBe("1 of 2");
    press("1 of 2. Show the next one");
    await go();
    expect([head(), one(".next")?.textContent]).toEqual(["Ship B?", "2 of 2"]);
    await go(SETTLED);
    press("Not now");
    await go();
    expect(head()).toBe("Record it?");
    fireEvent.keyDown(field(), { key: "Escape" });
    await work([]);
    expect([isOpen(), line()]).toEqual([false, "rest"]);
  });

  it("gives Tab the buttons in order, then the next thing, then the line again", async () => {
    const { hotkey } = await bar({ list: [row("job:a", "Ship A?"), row("job:b", "Ship B?")], replies: ["Ship", "Hold"] });
    await hotkey();
    const stops = all("#surface textarea, #surface button").filter((b) => b.tabIndex >= 0);
    expect(stops.map((b) => b.textContent)).toEqual(["", "Ship", "Hold", "Answer in words", "Not now", "1 of 2"]);
    const last = stops[stops.length - 1];
    last.focus();
    fireEvent.keyDown(last, { key: "Tab" });
    expect(document.activeElement).toBe(field());
    fireEvent.keyDown(field(), { key: "Tab", shiftKey: true });
    expect(document.activeElement).toBe(last);
    // Every control has a name for a screen reader.
    for (const b of all("#surface button")) expect(b.textContent || b.getAttribute("aria-label")).toBeTruthy();
  });

  it("is what the newest list says, whichever way the answers land when changes come close together", async () => {
    for (const newestFirst of [true, false]) {
      const { daemon, send } = await bar({ list: ["a", "b", "c"].map((id) => row(`job:${id}`, `Ship ${id}?`)) });
      const waits = ["a", "b", "c"];
      const lists: (() => void)[] = [];
      // Each answer holds what waited when it was asked for, and lands when the test says so.
      daemon.workList.mockImplementation(() => {
        const now = paged(waits.map((id) => row(`job:${id}`, `Ship ${id}?`)));
        return new Promise((land) => lists.push(() => land(now as never)));
      });
      while (waits.length) {
        waits.shift();
        send({ type: "work", detail: "{}" });
        await go();
      }
      while (lists.length) {
        (newestFirst ? lists.pop() : lists.shift())!();
        await go();
      }
      expect([newestFirst, line()]).toEqual([newestFirst, "rest"]);
      // The three changes took one read, and one more for all that came during it.
      expect(daemon.workList.mock.calls.length).toBeLessThanOrEqual(3);
      end();
      vi.useRealTimers();
    }
  });

  it("shows although something changes during every read", async () => {
    const { daemon, send } = await bar();
    expect(line()).toBe("rest");
    daemon.workList.mockImplementation(async () => {
      setTimeout(() => send({ type: "work", detail: "{}" }), 100);
      await new Promise((r) => setTimeout(r, 300));
      return paged([row("job:a", "Ship it?", { asks: false })]) as never;
    });
    send({ type: "work", detail: "{}" });
    await go(400);
    expect(line()).toBe("waits");
  });

  it("is put off with Not now, which the daemon is told, and is not asked again", async () => {
    const { daemon, hotkey, listed } = await bar({ list: [row("job:a", "Ship it?")] });
    await hotkey();
    listed([]);
    press("Not now");
    expect(head()).toBeUndefined();
    await go();
    expect(daemon.post).toHaveBeenCalledWith("/work/job%3Aa/mark", { mark: "hidden" });
    expect(daemon.jobAnswer).not.toHaveBeenCalled();
  });

  it("stays in front while something else comes up, and shows a new question of its own at once", async () => {
    const { hotkey, work } = await bar();
    await hotkey();
    pointer("pointerenter");
    // Nothing was in front, so a question shows at once under the pointer.
    await work([row("job:a", "Tabs or commas?")]);
    expect(head()).toBe("Tabs or commas?");
    type("a word");
    await work([row("job:b", "Merge it?"), row("job:a", "Tabs or commas?")]);
    expect([head(), one(".next")?.textContent]).toEqual(["Tabs or commas?", "2 of 2"]);
    await work([row("job:b", "Merge it?"), row("job:a", "With a header line?")]);
    expect([head(), field().value]).toEqual(["With a header line?", "a word"]);
    await work([row("job:b", "Merge it?")]);
    expect(head()).toBe("Merge it?");
  });

  it("allows a command only with its own button, shows it whole, and sends no words", async () => {
    const question = `It wants to run this, and needs your yes:\nrm -r labels ${"x".repeat(400)}\n  && true`;
    const { daemon, hotkey } = await bar({ list: [row("session:s", question, { title: "Tide", say: true, allow: true, asks: false })], replies: ["Yes"] });
    await hotkey();
    expect(one(".cmd")?.textContent).toBe(question);
    expect(button("Yes")).toBeUndefined();
    press("Allow");
    await go();
    expect(words()).toBe("Allowing it for Tide");
    await go(3100);
    expect(daemon.post).toHaveBeenCalledWith("/work/session%3As/allow", { question });
    expect(daemon.post.mock.calls.some(([p]) => p.endsWith("/say"))).toBe(false);
    expect([line(), words()]).toEqual(["told", "Allowed for Tide"]);
    await go(4000);
    expect(line()).not.toBe("told");
  });

  it("says why a job stopped and tries it again with one press", async () => {
    const { daemon, hotkey } = await bar();
    const stopped = row("job:x", "This job stopped before it was finished.", { asks: false });
    const list = paged([stopped]);
    Object.assign(list.page.parts[0], { text: "The currency change", about: "It ran out of its hour. 212 of 900 orders were checked.", offer: { kind: "job", label: "Try again", goal: "The currency change", dir: "" } });
    daemon.workList.mockResolvedValue(list as never);
    daemon.post.mockResolvedValue(new Response(null, { status: 202 }));
    await hotkey();
    expect(head()).toBe("The currency change");
    for (const words of ["It ran out of its hour.", "This job stopped before it was finished."]) expect(more()).toContain(words);
    expect(all("#more .row button").map((b) => b.textContent)).toEqual(["Try again", "Not now"]);
    press("Try again");
    await go();
    expect(daemon.post).toHaveBeenCalledWith("/work/job%3Ax/step", { label: "Try again" });
  });

  it("shows a step at work at the press, and what came of it, with the pointer on the bar", async () => {
    const { daemon, hotkey, work } = await bar();
    const list = (over: object) => daemon.workList.mockResolvedValue({ headline: { ask: null }, items: [], page: { lead: "", needs: [], parts: [{ item: "owed:1", tier: "next", text: "Outline", replies: [], offer: null, ...over }] } } as never);
    list({ offer: { kind: "ask", label: "Outline the report", goal: "It is due on Friday", dir: "" } });
    daemon.post.mockResolvedValue(new Response(null, { status: 202 }));
    await hotkey();
    pointer("pointerenter");
    expect([head(), more().includes("It is due on Friday")]).toEqual(["Outline", true]);
    list({ step_state: "running" });
    press("Outline the report");
    expect([button("Outline the report"), one(".doing")?.textContent]).toEqual([undefined, "Outline the report"]);
    await go();
    list({ ready: { label: "Outline the report", text: "One. Two.", note: "", at: "" } });
    await work();
    expect([one(".made")?.textContent, button("Copy") !== undefined, button("Done") !== undefined]).toEqual(["One. Two.", true, true]);
  });
});

describe("what goes to somebody", () => {
  it("is a reply as it was changed, once it is stored as the owner read it, and never when taken back", async () => {
    const draft = (n: number, text = "Yes, at one.") => row(`draft:${n}`, `Lunch ${n}?`, { title: "Asha", draft: text, asks: false });
    const { daemon, hotkey, listed } = await bar({ list: [draft(1), draft(2), draft(3)] });
    // The daemon stores a reply on one line.
    daemon.draftPress.mockImplementation(async (_id, _act, reply = "") => reply.replace(/\n/g, " "));
    const reply = () => one("#more textarea") as HTMLTextAreaElement;
    await hotkey();
    fireEvent.input(reply(), { target: { value: "Yes,\nat two." } });
    // A space in it is typed.
    expect(fireEvent.keyDown(reply(), { code: "Space", key: " " })).toBe(true);
    listed([draft(1, "Yes, at two."), draft(2), draft(3)]);
    press("Send");
    await go();
    expect([reply().value, more().includes("Read it once more")]).toEqual(["Yes, at two.", true]);
    await go(SETTLED);
    press("Send");
    await go(2900);
    expect([isOpen(), said(), daemon.draftPress.mock.calls.length]).toEqual([false, "Sending to Asha: Yes, at two.", 1]);
    listed([draft(2), draft(3)]);
    await go(200);
    expect(daemon.draftPress.mock.calls).toEqual([["draft:1", "reply", "Yes,\nat two."], ["draft:1", "send", "Yes, at two."]]);
    // The next is taken back within the wait.
    await hotkey();
    expect(head()).toBe("Lunch 2?");
    press("Send");
    await go(1000);
    press("Undo");
    expect([isOpen(), reply().value]).toEqual([true, "Yes, at one."]);
    await go(5000);
    expect(daemon.draftPress).toHaveBeenCalledTimes(2);
    // A second one within the wait lets the first go at once, and only the second can still be taken back.
    await go(SETTLED);
    press("Send");
    await hotkey();
    expect(head()).toBe("Lunch 3?");
    await go(SETTLED);
    press("Send");
    await go();
    expect(daemon.draftPress.mock.calls.slice(2)).toEqual([["draft:2", "send", "Yes, at one."]]);
    await go(SETTLED);
    press("Undo");
    await go(5000);
    expect(daemon.draftPress).toHaveBeenCalledTimes(3);
  });

  it.each(["put off", "changed", "changed back"])("is never a reply that was %s while it was being stored", async (act) => {
    const { daemon, hotkey } = await bar({ list: [row("draft:1", "Lunch?", { title: "Asha", draft: "Yes.", asks: false })] });
    let stored = () => {};
    daemon.draftPress.mockImplementation((_id, _act, reply = "") => new Promise((r) => (stored = () => r(reply))));
    const change = (value: string) => fireEvent.input(one("#more textarea")!, { target: { value } });
    await hotkey();
    change("Yes, at two.");
    press("Send");
    await go(SETTLED);
    if (act === "put off") press("Not now");
    else change(act === "changed" ? "No." : "Yes.");
    await go();
    stored();
    await go(5000);
    expect([daemon.draftPress.mock.calls.map(([, how]) => how), button("Undo")]).toEqual([["reply"], undefined]);
    if (act !== "put off") expect((one("#more textarea") as HTMLTextAreaElement).value).toBe(act === "changed" ? "No." : "Yes.");
  });

  it("is never something the daemon has just put in the place of what the owner saw", async () => {
    const review = (verdict: string, over = {}) => row("review:1", "Retry", { review: { id: 1, number: 7, url: "u", verdict: { verdict, why: "it is small", note: "Lock the row.", ...over } }, asks: false });
    const draft = (text: string) => row("draft:1", "Lunch?", { title: "Asha", draft: text, asks: false });
    const session = (question: string, over = {}) => row("session:s", question, { say: true, asks: false, ...over });
    const { daemon, hotkey, work } = await bar();
    await hotkey();
    // Each pair is what was there and what a list brought in its place, with the button a press then lands on.
    for (const [was, is, name, says] of [
      [review("not_ready"), review("ready"), "Approve #7"],
      [review("ready"), review("ready", { why: "it is large" }), "Approve #7"],
      [draft("Yes."), draft("No."), "Send"],
      [session("Merge it?"), session("Merge it?", { allow: true }), "Allow"],
      [session("Merge it?"), session("Merge it?"), "Not yet", ["Not yet"]],
    ] as [WorkRow, WorkRow, string, string[]?][]) {
      await work([was], ["Yes"]);
      await go(SETTLED);
      await work([is], says ?? ["Yes"]);
      await go(10);
      press(name);
      await go();
      expect([name, isOpen(), button("Undo")]).toEqual([name, true, undefined]);
    }
    await go(4000);
    expect(daemon.post.mock.calls.filter(([p]) => /approve|say|allow/.test(p))).toEqual([]);
    expect(daemon.draftPress).not.toHaveBeenCalled();
  });

  it("is an approval that waits like a reply, and one the daemon refused is not offered again", async () => {
    const review = { id: 1, number: 7, url: "https://example.test/pull/7", verdict: { verdict: "ready", why: "it is small", head: "c1" } };
    const { daemon, hotkey, listed } = await bar({ list: [row("review:1", "Retry", { review, asks: false })] });
    const approved = () => daemon.post.mock.calls.filter(([p]) => p === "/reviews/1/approve").length;
    await hotkey();
    press("Approve #7");
    await go(1000);
    expect(words()).toBe("Approving #7");
    press("Undo");
    await go(4000);
    expect(approved()).toBe(0);
    daemon.post.mockImplementation(async (p) => (p.endsWith("/approve") ? new Response("The pull request has new commits.", { status: 409 }) : new Response(null, { status: 204 })));
    press("Approve #7");
    await go(3100);
    expect([approved(), words()]).toEqual([1, "The pull request has new commits."]);
    await hotkey();
    expect([head(), button("Approve #7")]).toEqual(["Retry", undefined]);
    // A review of another state can be approved.
    listed([row("review:1", "Retry", { review: { ...review, verdict: { ...review.verdict, head: "c2" } } as never, asks: false })]);
    daemon.post.mockResolvedValue(new Response(null, { status: 204 }));
    await hotkey();
    await hotkey();
    await go(SETTLED);
    press("Approve #7");
    await go(3100);
    expect([approved(), line(), words()]).toEqual([2, "told", "Approved #7"]);
  });

  it("keeps a reply that is being changed, though its item has gone from the list", async () => {
    const draft = (n: number) => row(`draft:${n}`, `Lunch ${n}?`, { title: "Asha", draft: "Yes.", asks: false });
    const { hotkey, work } = await bar({ list: [draft(1)] });
    await hotkey();
    const change = (value: string) => fireEvent.input(one("#more textarea")!, { target: { value } });
    change("No.");
    await work([draft(3)]);
    expect([head(), (one("#more textarea") as HTMLTextAreaElement).value]).toEqual(["Lunch 1?", "No."]);
    change("Yes.");
    await go();
    expect(head()).toBe("Lunch 3?");
  });
});

describe("a notice", () => {
  it("carries its own buttons, and names no row with a dash", async () => {
    const { daemon, notice } = await bar();
    notice("Morning brief", { body: "Nothing urgent.", actions: [{ key: "default", label: "Open in June" }, { key: "done", label: "Done" }] });
    one("#line")!.click();
    await go();
    expect([head(), more().includes("Nothing urgent.")]).toEqual(["Morning brief", true]);
    await go(SETTLED);
    press("Done");
    expect(daemon.post).toHaveBeenCalledWith("/notices/brief/-/action", expect.objectContaining({ action: "done" }));
  });

  it("waits while the owner is at the bar unless it runs out, and those that waited come in order", async () => {
    const { hotkey, notice, leave } = await bar({ list: [row("job:a", "Ship it?")] });
    await hotkey();
    pointer("pointerenter");
    await go();
    notice("Brief");
    notice("Second");
    await go();
    expect([head(), one(".next")?.textContent]).toEqual(["Ship it?", "1 of 3"]);
    const expires = () => new Date(Date.now() + 60_000).toISOString();
    notice("Record it?", { expires: expires() });
    notice("Record this one too?", { expires: expires() });
    await go();
    expect(head()).toBe("Record it?");
    for (const next of ["Record this one too?", "Brief", "Second"]) {
      await go(SETTLED);
      press("Dismiss");
      await go();
      expect(head()).toBe(next);
    }
    // Closed in the main window, it closes here too.
    const { closeNotice } = await import("../shared/notice");
    closeNotice({ kind: "brief", id: "", title: "Second" });
    window.dispatchEvent(new StorageEvent("storage", { key: "june-notice-closed", newValue: localStorage.getItem("june-notice-closed") }));
    await go();
    expect(head()).toBe("Ship it?");
    leave();
  });

  it("goes by itself after its time, but not under the pointer, and at its own end when it has one", async () => {
    const { notice } = await bar();
    notice("Brief");
    await go();
    pointer("pointerenter");
    await go(30_000);
    expect(line()).toBe("asks");
    pointer("pointerleave");
    await go(4100);
    expect(line()).toBe("notice");
    await go(10_100);
    expect(line()).toBe("rest");
    notice("Record it?", { expires: new Date(Date.now() + 2000).toISOString() });
    await go(1900);
    expect(line()).toBe("notice");
    await go(200);
    expect(line()).toBe("rest");
  });
});

describe("June's jobs", () => {
  it("are counted beside their blocks, and each has its own Stop while the bar is open", async () => {
    const { daemon, code, work } = await bar();
    code("a", "running", "Export the prices\nAn earlier attempt stopped.");
    code("b", "queued");
    code("c", "running");
    expect([line(), words(), pictures()]).toEqual(["jobs", "2 jobs runningnothing needs you", ["jobs"]]);
    one("#line")!.click();
    daemon.workList.mockResolvedValue({ ...paged([]), items: ["a", "c"].map((id) => ({ id: `job:${id}`, state: "in_progress", source: "job", title: `Job ${id}` })) } as never);
    await go();
    code("a", "running", "Job a", "Running the tests");
    expect(one(".job small")?.textContent).toBe("Running the tests");
    // While the button is down nothing moves, and the list is brought up to date once it is up.
    const names = () => all(".job p").map((p) => p.firstChild?.textContent);
    fireEvent.pointerDown(one("#more")!, { button: 0 });
    code("a", "done", "Job a");
    expect(names()).toEqual(["Job a", "Job c"]);
    fireEvent.pointerUp(one("#more")!, { button: 0 });
    await go();
    expect(names()).toEqual(["Job c"]);
    // A press meant for the first is not taken by the one that has just come to its place, and a later one is.
    press("Stop Job c");
    expect(daemon.jobStop).not.toHaveBeenCalled();
    await go(SETTLED);
    press("Stop Job c");
    expect(daemon.jobStop.mock.calls).toEqual([["c"]]);
    await work();
  });

  it("keep a finished one in front while another runs, asks and ends under it, and say when one ended", async () => {
    const { daemon, hotkey, work, code } = await bar();
    const ready = { label: "Finished", text: "All tidy.", note: "It left its work on a branch.", at: "2026-01-01T10:00:00Z" };
    const told = (needs: string[], ...items: Partial<WorkRow>[]) => daemon.workList.mockResolvedValue({ headline: { ask: null }, items, page: { lead: "", needs, parts: [{ item: "job:f", text: "Tidy the list", ready }, ...items.map((i) => ({ item: i.id, text: i.title }))] } } as never);
    const export_ = (state: string) => ({ id: "job:r", state, source: "job", title: "Export the prices" });
    told([], export_("in_progress"));
    code("r", "running", "Export the prices");
    await hotkey();
    expect([head(), one(".job p")?.textContent]).toEqual(["Tidy the list", "Export the prices"]);
    told(["job:r"], export_("needs_you"));
    code("r", "stuck");
    await work();
    expect([head(), one(".job"), one(".next")?.textContent]).toEqual(["Tidy the list", null, "+1"]);
    told([]);
    await work();
    expect([head(), one(".next")]).toEqual(["Tidy the list", null]);
    await hotkey();
    code("z", "running", "Move the tables");
    code("z", "done", "Move the tables");
    expect([line(), words()]).toEqual(["ended", "FinishedMove the tables"]);
    await go(4100);
    expect(line()).toBe("rest");
  });
});

describe("a call", () => {
  it("says what its stop is for in the open bar, and stays ended when a slow read of it comes late", async () => {
    const { daemon, send, hotkey } = await bar();
    const call = { window: "", started_at: new Date().toISOString() };
    daemon.meetingLive.mockResolvedValue(call);
    send({ type: "recording", text: "on" });
    await go();
    let late = (_: typeof call) => {};
    daemon.meetingLive.mockReturnValueOnce(new Promise((done) => (late = done)));
    await hotkey();
    expect(button("Stop recording")!.parentElement!.textContent).toMatch(/^Recording0:0\d$/);
    daemon.meetingLive.mockResolvedValue(null);
    send({ type: "recording", text: "off" });
    await go();
    late(call);
    await go(1000);
    expect(button("Stop recording")).toBeUndefined();
    // One that fails does not stand in the way of the one before it.
    daemon.meetingLive.mockReturnValueOnce(new Promise((done) => (late = done))).mockResolvedValueOnce(undefined);
    send({ type: "recording", text: "on" });
    send({ type: "recording", text: "on" });
    await go();
    late(call);
    await go();
    expect(button("Stop recording")).toBeDefined();
  });

  it("leaves the bar where it is unless the owner chose to hide it", async () => {
    const { daemon, send, notice, hotkey } = await bar();
    daemon.meetingLive.mockResolvedValue({ window: "Platform sync", started_at: new Date().toISOString() });
    send({ type: "recording", text: "on" });
    await go(60_000);
    const hidden = () => one("#surface")!.hidden;
    expect([hidden(), line()]).toEqual([false, "record"]);
    const { h } = await import("./store");
    const { store } = await import("./main");
    const choose = async (hides: "calls" | "always") => {
      flushSync(() => store.dispatch(h.hideChosen(hides)));
      await go();
    };
    await choose("calls");
    expect(hidden()).toBe(true);
    daemon.meetingLive.mockResolvedValue(null);
    send({ type: "recording", text: "off" });
    await go();
    expect(hidden()).toBe(false);
    await choose("always");
    expect(hidden()).toBe(true);
    await hotkey();
    expect(hidden()).toBe(false);
    await hotkey();
    expect(hidden()).toBe(true);
    notice("Call Tomas");
    await go();
    expect(hidden()).toBe(false);
    await go(60_000);
    expect(hidden()).toBe(true);
    // A send that failed is told, whatever was chosen.
    flushSync(() => store.dispatch(h.troubled({ says: "June could not send that." } as never)));
    expect(hidden()).toBe(false);
  });

  it("is announced, then June is off the screen until the hotkey brings her back for one use", async () => {
    const { daemon, hotkey, send, work } = await bar({ stored: { "june-bar-hides": "calls" } });
    daemon.meetingLive.mockResolvedValue({ window: "Platform sync", started_at: new Date(Date.now() - 760_000).toISOString() });
    send({ type: "recording", text: "on" });
    await go();
    expect([line(), words(), one(".clock")?.textContent, button("Stop recording") !== undefined]).toEqual(["record", "Platform sync", "12:40", true]);
    const { sound } = await import("./talking");
    send({ id: "meeting", type: "level", detail: '{"mic":0.2,"speaker":0.6}' });
    expect(sound.now).toEqual({ mic: 0.2, speaker: 0.6 });
    const hidden = () => one("#surface")!.hidden;
    await go(4100);
    expect(hidden()).toBe(true);
    await work([row("job:a", "Ship it?")]);
    expect(hidden()).toBe(true);
    await hotkey();
    expect([hidden(), isOpen()]).toEqual([false, true]);
    await hotkey();
    expect(hidden()).toBe(true);
    daemon.meetingLive.mockResolvedValue(null);
    send({ type: "recording", text: "off" });
    await go();
    expect([hidden(), line()]).toEqual([false, "waits"]);
  });
});

describe("a talk during a call", () => {
  async function both() {
    const it = await bar();
    it.daemon.meetingLive.mockResolvedValue({ window: "Platform sync", started_at: new Date().toISOString() });
    it.send({ type: "recording", text: "on" });
    await go(5000);
    await it.hotkey();
    fireEvent.keyDown(field(), { code: "Space", key: " ", shiftKey: true });
    await go();
    return it;
  }

  it("shows the recording's light and what waits, and lands on the call's stop, which an early second press does not press", async () => {
    const { daemon, work, voice } = await both();
    expect([line(), one(".wave canvas")?.dataset.recording, one(".waiting")]).toEqual(["voice", "true", null]);
    await go(1100);
    const announced = () => all("#talk [aria-live]").map((s) => s.textContent).filter(Boolean);
    expect(announced()).toEqual(["The call is being recorded."]);
    voice({ type: "line", text: "open" });
    voice({ type: "heard", text: "what is left" });
    await go(1100);
    expect(one("#talk [role=status]")!.textContent).toBe("what is left");
    await work([row("job:a", "Ship it?")]);
    voice({ type: "line", text: "open" });
    await go(1100);
    expect([pictures(), announced()]).toEqual([["hear", "wait"], ["The call is being recorded.", "Something waits for you."]]);
    press("Stop talking");
    await go(100);
    expect([line(), one("#surface")!.hidden]).toEqual(["record", false]);
    press("Stop recording");
    expect(daemon.meetingStop).not.toHaveBeenCalled();
    await go(900);
    press("Stop recording");
    expect(daemon.meetingStop).toHaveBeenCalledTimes(1);
  });

  it("keeps the call and its stop on screen when a talk is stopped before it connects", async () => {
    const { daemon, hotkey, send } = await bar();
    daemon.meetingLive.mockResolvedValue({ window: "Platform sync", started_at: new Date().toISOString() });
    send({ type: "recording", text: "on" });
    await go(5000);
    daemon.voiceStart.mockImplementationOnce(() => new Promise(() => {}));
    await hotkey();
    flushSync(() => fireEvent.keyDown(field(), { code: "Space", key: " ", shiftKey: true }));
    press("Stop talking");
    await go(100);
    expect([line(), one("#surface")!.hidden]).toEqual(["record", false]);
  });

  it("leaves June's own picture of the screen with its words", async () => {
    const { conceal } = await both();
    conceal(true);
    expect(document.body.style.opacity).toBe("0");
  });
});

describe("stopping a talk that a call runs under", () => {
  const live = { active: true, id: "v1", state: "listening", line: "open" };
  /** A talk during a call, with a daemon that answers the stop after `late` milliseconds, and fails to when told. */
  async function talking(late: number, fails = false) {
    const it = await bar();
    it.daemon.meetingLive.mockResolvedValue({ window: "Platform sync", started_at: new Date().toISOString() });
    it.daemon.voiceStop.mockImplementation(() => new Promise((done) => setTimeout(() => done(!fails), late)));
    it.send({ type: "recording", text: "on" });
    await go(5000);
    await it.hotkey();
    fireEvent.keyDown(field(), { code: "Space", key: " ", shiftKey: true });
    await go();
    // What the daemon answers once the talk is over there.
    it.daemon.voiceStatus.mockResolvedValue({ ...live, active: false });
    return it;
  }

  it.each([
    [0, false],
    [2000, false],
    [2000, true],
  ])("changes the frame with one press, and a second press at once stops no call (answer after %i ms, failed: %s)", async (late, fails) => {
    for (const gap of [80, 300]) {
      const { daemon } = await talking(late, fails);
      press("Stop talking");
      expect(line()).toBe("record");
      await go(gap);
      press("Stop recording");
      await go(3000);
      expect(daemon.meetingStop, `${gap}`).not.toHaveBeenCalled();
      end();
    }
  });

  it.each([1000, 2500])("takes a press %i ms later for the call's own stop", async (gap) => {
    const { daemon } = await talking(2000);
    press("Stop talking");
    await go(gap);
    press("Stop recording");
    expect(daemon.meetingStop).toHaveBeenCalledTimes(1);
  });

  it("brings the talk back when the daemon still runs it", async () => {
    const { daemon } = await talking(2000, true);
    daemon.voiceStatus.mockResolvedValue(live);
    press("Stop talking");
    expect(line()).toBe("record");
    await go(2100);
    expect([line(), button("Stop talking") !== undefined]).toEqual(["voice", true]);
  });

  it("says June is not running when the stop fails and nothing answers", async () => {
    const { daemon, store } = await talking(0, true);
    daemon.voiceStatus.mockResolvedValue(null);
    press("Stop talking");
    await go(100);
    expect(store.getState().trouble?.says).toContain("June is not running");
  });

  it("lets nothing the closed session still says change the view", async () => {
    const { store, voice } = await talking(2000);
    press("Stop talking");
    const { view } = store.getState();
    for (const [type, text] of [["heard", "more"], ["said", "more"], ["state", "speaking"], ["line", "open"], ["mic", "muted"]] as const) voice({ type, text });
    expect([store.getState().view === view, line()]).toEqual([true, "record"]);
  });

  it("leaves a talk begun during a slow stop alone", async () => {
    const { daemon, store } = await talking(2000);
    press("Stop talking");
    daemon.voiceStart.mockResolvedValue("v2");
    daemon.voiceStatus.mockResolvedValue(live);
    const { toggleVoice } = await import("./talking");
    daemon.voiceStatus.mockResolvedValue({ ...live, id: "v2" });
    await store.dispatch(toggleVoice());
    daemon.voiceStatus.mockResolvedValue(live);
    await go(2500);
    expect([store.getState().view.voice, line()]).toEqual(["v2", "voice"]);
  });
});

describe("talking", () => {
  it("takes the line, stops there also when June is gone, and gives half a question back with the keyboard", async () => {
    const { daemon, hotkey, voice } = await bar();
    await hotkey();
    type("half a question");
    fireEvent.keyDown(field(), { code: "Space", key: " ", shiftKey: true });
    await go();
    expect([isOpen(), line(), words(), pictures()]).toEqual([false, "voice", undefined, ["ponder"]]);
    voice({ type: "line", text: "open" });
    voice({ type: "heard", text: "what is left" });
    expect(words()).toBe("what is left");
    voice({ type: "state", text: "thinking" });
    voice({ type: "tool", text: "look" });
    expect([words(), pictures()]).toEqual(["what is left", ["ponder"]]);
    voice({ type: "state", text: "speaking" });
    voice({ type: "said", text: "Two tables are done. The third still needs its last column." });
    expect(words()).toBe("Two tables are done. The third still needs its last column.");
    // A press on the frame opens nothing under it.
    one("#talk")!.click();
    await go();
    expect([isOpen(), one("#more")]).toEqual([false, null]);
    daemon.voiceStop.mockRejectedValue(new Error("no June"));
    await go(SETTLED);
    press("Stop talking");
    await go();
    expect([isOpen(), field().value, document.activeElement === field()]).toEqual([true, "half a question", true]);
  });

  it("says what keeps June from hearing, and that the line is lost for good", async () => {
    const { voice, send } = await bar();
    const { store } = await import("./main");
    const { send: put } = await import("./june");
    const { sound } = await import("./talking");
    store.dispatch(put({ kind: "voiceOn", id: "v1" }));
    const says = (type: DaemonEvent["type"], text = "") => (voice({ type, text }), words());
    says("line", "open");
    // The sound goes to the dots without the store, and only this session's.
    const drawn = store.getState();
    voice({ type: "level", detail: '{"mic":0.5,"speaker":0}' });
    send({ id: "mic-test", type: "level", detail: '{"mic":0.9,"speaker":0}' });
    expect([sound.now.mic, store.getState() === drawn]).toEqual([0.5, true]);
    expect(says("mic", "quiet")).toBe("You are very quiet. Come closer.");
    expect(says("heard", "hello")).toBe("hello");
    expect(says("mic", "silent")).toBe("No sound from the microphone.");
    expect(says("mic", "muted")).toBe("Microphone is muted");
    says("mic", "ok");
    expect([says("line", "reconnecting"), one(".ico")?.getAttribute("data-icon")]).toEqual([undefined, "line"]);
    says("line", "open");
    says("line", "reconnecting");
    await go(15_100);
    expect(words()).toBe("Still no line. I keep the last 15 s.");
    expect(says("line", "open")).toBe("Back. Say the last part again.");
    says("line", "reconnecting");
    send({ id: "v1", type: "state", text: "idle" });
    await go();
    expect([isOpen(), field().placeholder]).toEqual([true, "Talking is not reachable now. Type instead."]);
  });

  it("says that it would not start, leaves the last answer, and offers its setup where there is none", async () => {
    const { daemon, hotkey, ask, send } = await bar();
    daemon.canTalk.mockResolvedValue(false);
    daemon.voiceStart.mockRejectedValue(new Error("Voice needs a Gemini key."));
    await hotkey();
    expect(button("Set up talking")).toBeDefined();
    await ask("what is on my screen");
    send({ type: "answer", text: "A spreadsheet." });
    send({ type: "done" });
    fireEvent.keyDown(field(), { code: "Space", key: " ", shiftKey: true });
    await go();
    expect(more()).toContain("Voice needs a Gemini key.");
    expect(one(".ans")?.textContent).toBe("A spreadsheet.");
    await ask("and now");
    expect(more()).not.toContain("Voice needs a Gemini key.");
    send({ type: "answer", text: "A letter." });
    send({ type: "done" });
    press("Set up talking");
    expect(JSON.parse(localStorage.getItem("june-open-at")!)).toEqual({ place: "settings", id: "voice" });
  });

  it("leaves a bar that was open folded, also when stopped before the session began", async () => {
    const { daemon, hotkey } = await bar();
    daemon.voiceStart.mockImplementationOnce(() => new Promise(() => {}));
    await hotkey();
    flushSync(() => fireEvent.keyDown(field(), { code: "Space", key: " ", shiftKey: true }));
    fireEvent.keyDown(document.body, { key: "Escape" });
    await go();
    expect([line(), isOpen()]).toEqual(["rest", false]);
  });

  it("shows the talk at the press, while the microphone is still being opened, and can be stopped there", async () => {
    const { daemon, hotkey } = await bar({ list: [row("job:a", "Ship it?")] });
    let refuse = (_: Error) => {};
    daemon.voiceStart.mockImplementationOnce(() => new Promise((_, no) => (refuse = no)));
    await hotkey();
    type("half a question");
    flushSync(() => fireEvent.keyDown(field(), { code: "Space", key: " ", shiftKey: true }));
    expect([line(), pictures(), head()]).toEqual(["voice", ["ponder", "wait"], undefined]);
    fireEvent.keyDown(document.body, { key: "Escape" });
    refuse(new Error("voice session was stopped while starting"));
    await go();
    expect(daemon.voiceStop).toHaveBeenCalledTimes(1);
    expect([field().value, document.activeElement === field(), more().includes("stopped while")]).toEqual(["half a question", true, false]);
  });

  it("keeps the talk and its Stop while something waits to go, which can still be taken back", async () => {
    const { daemon, hotkey, voice } = await bar({ list: [row("job:a", "Ship it?")], replies: ["Ship"] });
    await hotkey();
    press("Ship");
    await hotkey();
    flushSync(() => fireEvent.keyDown(field(), { code: "Space", key: " ", shiftKey: true }));
    const there = () => [line(), button("Stop talking") !== undefined, button("Undo") !== undefined, one(".told")?.textContent?.includes("Sending to a: Ship")];
    expect(there()).toEqual(["voice", true, true, true]);
    await go();
    voice({ type: "line", text: "open" });
    expect(there()).toEqual(["voice", true, true, true]);
    await go(SETTLED);
    press("Undo");
    await go(4000);
    expect([line(), button("Stop talking") !== undefined, button("Undo"), daemon.jobAnswer.mock.calls.length]).toEqual(["voice", true, undefined, 0]);
  });

  it("says why nothing came of a press to talk or to dictate", async () => {
    const { daemon, hotkey } = await bar();
    await hotkey();
    const keys = { talk: () => fireEvent.keyDown(field(), { code: "Space", key: " ", shiftKey: true }), dictate: () => fireEvent.keyDown(field(), { code: "Space", key: " " }) };
    const said = async (press: () => unknown) => {
      press();
      await go();
      const says = one(".trouble")?.textContent;
      await hotkey();
      await hotkey();
      return [says, one(".trouble"), line()];
    };
    // The daemon went without the bar having noticed yet, then it was seen to be gone.
    daemon.voiceStart.mockResolvedValue(null as never);
    expect(await said(keys.talk)).toEqual(["June is not running, so she cannot hear you.", null, "open"]);
    daemon.probe.mockResolvedValue(false);
    await go(32_000);
    for (const press of [keys.talk, keys.dictate]) expect(await said(press)).toEqual(["June is not running, so she cannot hear you.", null, "open"]);
    expect([daemon.voiceStart.mock.calls.length, daemon.startDictation.mock.calls.length]).toEqual([1, 0]);
  });

  it("types what is dictated: Space on an empty line starts it, a second one ends it, and in an answer to somebody it is a space", async () => {
    const { daemon, hotkey, listed } = await bar();
    listed([row("job:a", "Ship it?")]);
    await hotkey();
    const space = () => fireEvent.keyDown(document.activeElement!, { code: "Space", key: " " });
    press("Answer in words");
    expect(space()).toBe(true);
    fireEvent.keyDown(field(), { key: "Escape" });
    expect(space()).toBe(false);
    await go();
    expect([daemon.startDictation.mock.calls.length, line(), words()]).toEqual([1, "voice", undefined]);
    space();
    await go();
    expect([field().value, document.activeElement === field()]).toEqual(["a few words", true]);
    expect(space()).toBe(true);
  });
});

describe("the pointer", () => {
  it("opens the bar only on something that waits, and closes it only when it leaves and nothing is being done", async () => {
    const { did, work, leave } = await bar();
    pointer("pointerenter");
    // At rest it only wakes the dots.
    await go(1000);
    expect([isOpen(), words(), pictures()]).toEqual([false, undefined, ["rest"]]);
    pointer("pointerleave");
    await work([row("job:a", "Ship it?", { asks: false })]);
    pointer("pointerenter");
    await go(290);
    expect(isOpen()).toBe(false);
    await go(20);
    expect(isOpen()).toBe(true);
    // The pointer takes no keyboard from the owner's other windows.
    expect(did).not.toContain("raise");
    pointer("pointerleave");
    await go(300);
    expect(isOpen()).toBe(true);
    await go(30);
    expect(isOpen()).toBe(false);
    // The page is not told of every leaving, so the shell's word counts too.
    pointer("pointerenter");
    await go(310);
    leave();
    await go(330);
    expect(isOpen()).toBe(false);
    pointer("pointerenter");
    await go(310);
    // After a press the bar stays as tall as the pointer is low, for a moment or until the pointer leaves.
    const tall = () => one("#sheet")!.style.minHeight;
    flushSync(() => fireEvent.click(one("#more")!, { clientY: 300 }));
    expect(tall()).toBe("322px");
    await go(1300);
    expect(tall()).toBe("");
    // Typed words keep it open.
    type("a");
    pointer("pointerleave");
    await go(1000);
    expect(isOpen()).toBe(true);
  });

  it("leaves the keyboard where it is, and the hotkey gives it to a bar that is open without it", async () => {
    const { did, hotkey } = await bar({ list: [row("job:a", "Ship it?")] });
    pointer("pointerenter");
    await go(310);
    expect([isOpen(), did.includes("raise")]).toEqual([true, false]);
    await hotkey();
    expect([isOpen(), did.includes("raise"), document.activeElement === field()]).toEqual([true, true, true]);
    await hotkey();
    expect(isOpen()).toBe(false);
  });

  it("gives the keyboard to a reply that is pressed on a bar the pointer opened, and leaves the caret there", async () => {
    const { did, store } = await bar({ list: [row("draft:1", "Lunch?", { title: "Asha", draft: "Yes.", asks: false })] });
    pointer("pointerenter");
    await go(400);
    expect([isOpen(), did.filter((d) => d === "raise")]).toEqual([true, []]);
    const reply = one("#more textarea")!;
    fireEvent.pointerDown(reply);
    await go();
    // The browser moves the caret with the mousedown that follows.
    reply.focus();
    await go(1000);
    expect([did.filter((d) => d === "raise").length, store.getState().keys, document.activeElement === reply]).toEqual([1, true, true]);
  });

  it("does not fold the bar while a button is held, and every way a press can end lets it go", async () => {
    const { leave } = await bar({ list: [row("job:a", "Ship it?")] });
    const away = { clientX: 5000, clientY: 5000 };
    const ends: [string, () => unknown][] = [
      ["let go outside", () => fireEvent.pointerUp(window, { button: 0, ...away })],
      ["a menu", () => fireEvent.contextMenu(document.body, away)],
      ["another window", () => window.dispatchEvent(new Event("blur"))],
      ["a move with no button down", () => fireEvent.pointerMove(window, { buttons: 0, ...away })],
    ];
    for (const [how, over] of ends) {
      pointer("pointerenter");
      await go(310);
      expect(isOpen(), how).toBe(true);
      fireEvent.pointerDown(one("#more")!, { button: 0 });
      // Words already selected are not picked up by the system's own drag.
      expect(fireEvent.dragStart(one("#more")!)).toBe(false);
      pointer("pointerleave");
      leave();
      await go(2000);
      expect(isOpen(), how).toBe(true);
      over();
      await go(2000);
      expect(isOpen(), how).toBe(false);
    }
  });
});

describe("a bar the owner has turned away from", () => {
  it("folds during a talk, which goes on in the pill", async () => {
    const { daemon, store, voice } = await bar();
    const { send: put } = await import("./june");
    flushSync(() => store.dispatch(put({ kind: "voiceOn", id: "v1" })));
    voice({ type: "heard", text: "what is left" });
    for (const [how, turn] of [["leaves", () => pointer("pointerleave")], ["another window", () => ((real = AWAY), window.dispatchEvent(new Event("blur")))]] as const) {
      pointer("pointerenter");
      store.dispatch((await import("./june")).open(false));
      await go(400);
      expect(isOpen(), how).toBe(true);
      turn();
      await go(1000);
      expect([isOpen(), line(), daemon.voiceStop.mock.calls.length], how).toEqual([false, "voice", 0]);
    }
  });

  it("folds when another window takes the keyboard, also where the pointer left untold", async () => {
    await bar();
    pointer("pointerenter");
    one("#line")!.click();
    await go(400);
    real = AWAY;
    window.dispatchEvent(new Event("blur"));
    await go(2000);
    expect(isOpen()).toBe(false);
  });

  it.each([false, true])("folds within two seconds of a pointer that left untold, asks only while that alone keeps it open, and drops a late answer (in a talk: %s)", async (talks) => {
    let asked = 0;
    let answer: (() => void) | undefined;
    let late = false;
    const { store, voice } = await bar({ list: [row("job:a", "Ship a?")], shell: { pointer: async () => {
      asked++;
      const at = real;
      if (late) await new Promise<void>((r) => (answer = r));
      return at;
    } } });
    if (talks) {
      const { send: put } = await import("./june");
      flushSync(() => store.dispatch(put({ kind: "voiceOn", id: "v1" })));
      voice({ type: "heard", text: "what is left" });
    }
    const rise = async () => {
      pointer("pointerenter");
      if (talks) store.dispatch((await import("./june")).open(false));
      await go(400);
    };
    await rise();
    await go(5000);
    expect(isOpen()).toBe(true);
    real = AWAY;
    await go(2000);
    expect([isOpen(), store.getState().over]).toEqual([false, false]);
    asked = 0;
    await go(10_000);
    expect(asked).toBe(0);
    // The pointer goes and comes back while the desktop is still answering.
    await rise();
    [late, real] = [true, AWAY];
    await go(1100);
    expect(answer).toBeDefined();
    late = false;
    pointer("pointerleave");
    pointer("pointerenter");
    await go(100);
    answer!();
    await go(3000);
    expect(isOpen()).toBe(true);
    pointer("pointerleave");
    await go(1000);
    if (talks) return;
    // A bar with the keyboard stays whatever the pointer does, so nothing is asked.
    one("#line")!.click();
    await go(400);
    asked = 0;
    await go(5000);
    expect([isOpen(), asked]).toEqual([true, 0]);
  });

  it("gives the keyboard back and folds after a press outside that gave it to nobody, and is told of presses only while it holds", async () => {
    const watched: boolean[] = [];
    let outside = () => {};
    const { did } = await bar({ shell: { watchPresses: (on) => void watched.push(on), onPressOutside: (run) => (outside = run) } });
    const releases = () => did.filter((d) => d === "release").length;
    pointer("pointerenter");
    one("#line")!.click();
    await go(400);
    pointer("pointerleave");
    await go(5000);
    expect([isOpen(), watched]).toEqual([true, [true]]);
    outside();
    await go(1000);
    expect([isOpen(), watched, releases()]).toEqual([false, [true, false], 1]);
    // Another window that takes the keyboard keeps it.
    one("#line")!.click();
    await go(400);
    outside();
    window.dispatchEvent(new Event("blur"));
    await go(1000);
    expect([isOpen(), releases()]).toEqual([false, 1]);
  });

  it("keeps an unread conversation and a dictation after a press outside, and a talk goes on in the pill", async () => {
    for (const [what, open] of [["conversation", true], ["dictation", true], ["talk", false]] as const) {
      let outside = () => {};
      const { daemon, hotkey, store, ask } = await bar({ shell: { onPressOutside: (run) => (outside = run) } });
      await hotkey();
      if (what === "conversation") await ask("What is left?");
      else if (what === "dictation") fireEvent.keyDown(field(), { code: "Space", key: " " });
      else store.dispatch((await import("./june")).send({ kind: "voiceOn", id: "v1" }));
      await go(SETTLED);
      // A talk is put on the open bar by a press on it.
      if (what === "talk") {
        const { open: opens, takeKeys } = await import("./june");
        (store.dispatch(opens(false)), store.dispatch(takeKeys()));
      }
      await go();
      expect([isOpen(), store.getState().held], what).toEqual([true, true]);
      outside();
      await go(1000);
      expect([isOpen(), store.getState().held, daemon.voiceStop.mock.calls.length], what).toEqual([open, false, 0]);
      end();
    }
  });

  it("is not held by a keyboard the desktop never gave it", async () => {
    for (const given of [true, false]) {
      const { store, hotkey } = await bar({ shell: { raise: async () => { if (!given) throw new Error("no"); } } });
      vi.spyOn(document, "hasFocus").mockReturnValue(given);
      await hotkey();
      expect(isOpen()).toBe(true);
      await go(1500);
      expect([isOpen(), store.getState().held]).toEqual([given, given]);
      end();
    }
  });

  it("stays behind a text field's own menu, and folds at the next press or window after it", async () => {
    let outside = () => {};
    await bar({ shell: { onPressOutside: (run) => (outside = run) } });
    const lose = () => window.dispatchEvent(new Event("blur"));
    for (const [after, turn] of [["a press", () => outside()], ["a window", lose], ["a press with the menu's end untold", () => outside()]] as const) {
      pointer("pointerenter");
      one("#line")!.click();
      await go(400);
      fireEvent.contextMenu(field());
      lose();
      pointer("pointerleave");
      await go(5000);
      expect(isOpen(), after).toBe(true);
      if (!after.endsWith("untold")) window.dispatchEvent(new Event("focus"));
      turn();
      await go(1000);
      expect(isOpen(), after).toBe(false);
    }
  });

  it("waits for a slow desktop to give the keyboard, and gives back one that comes after it was closed", async () => {
    let raised = () => {};
    const { did, hotkey } = await bar({ shell: { raise: () => new Promise((r) => (raised = r)) } });
    vi.spyOn(document, "hasFocus").mockReturnValue(false);
    await hotkey();
    await go(3000);
    raised();
    await go(500);
    window.dispatchEvent(new Event("focus"));
    await go(5000);
    expect([isOpen(), did.includes("release")]).toEqual([true, false]);
    await hotkey();
    await go(SETTLED);
    await hotkey();
    await hotkey();
    raised();
    await go();
    did.length = 0;
    window.dispatchEvent(new Event("focus"));
    expect([isOpen(), did]).toEqual([false, ["release"]]);
  });

  it("gives nothing back that it never asked for", async () => {
    const { did } = await bar();
    window.dispatchEvent(new Event("focus"));
    await go();
    expect(did).not.toContain("release");
  });

  it("is not held by a reply that comes back changed after it was closed", async () => {
    const { daemon, hotkey, store } = await bar({ list: [row("draft:1", "Lunch?", { title: "Asha", draft: "Yes.", asks: false })] });
    let stored = () => {};
    daemon.draftPress.mockImplementation(() => new Promise((r) => (stored = () => r("Yes, at two."))));
    await hotkey();
    fireEvent.input(one("#more textarea")!, { target: { value: "Yes,\nat two." } });
    press("Send");
    await hotkey();
    expect(isOpen()).toBe(false);
    stored();
    await go();
    expect(store.getState().held).toBe(false);
  });

  it("asks nothing more once the desktop cannot say where the pointer is, and folds and holds nothing by that", async () => {
    let asked = 0;
    const { store } = await bar({ list: [row("job:a", "Ship a?")], shell: { pointer: async () => (asked++, Promise.reject(new Error("no"))) } });
    pointer("pointerenter");
    await go(5000);
    expect([isOpen(), store.getState().over, asked]).toEqual([true, true, 3]);
    pointer("pointerleave");
    await go(1000);
    expect(isOpen()).toBe(false);
  });

  it("stays while the pointer is still on it", async () => {
    await bar();
    pointer("pointerenter");
    one("#line")!.click();
    await go(400);
    window.dispatchEvent(new Event("blur"));
    await go(1000);
    expect(isOpen()).toBe(true);
  });
});

describe("the pill at rest", () => {
  it("has a light that crosses it every nine and a half seconds, and draws nothing in between or while it is not on the screen", async () => {
    const frames: string[] = [];
    const at: number[] = [];
    let ink = "";
    const { getContext } = HTMLCanvasElement.prototype;
    HTMLCanvasElement.prototype.getContext = (() => ({ setTransform() {}, clearRect: () => void (frames.push(""), at.push(Date.now())), beginPath() {}, arc() {}, fill: () => void (frames[frames.length - 1] += ink), set fillStyle(v: string) { ink = v; } })) as never;
    const dark = () => (document.documentElement.dataset.theme = "dark");
    dark();
    const { daemon, send, leave } = await bar({ stored: { "june-bar-hides": "calls" } });
    for (const minutes of [0, 10]) {
      await go(minutes * 60_000);
      // Only the shell tells that this pointer has left.
      real = ON;
      flushSync(() => fireEvent.pointerOver(one(".pill")!));
      await go(1000);
      real = AWAY;
      leave();
      await go(10_000);
      frames.length = at.length = 0;
      dark();
      await go(28_500);
      // In three rounds of it no two frames in a row are the same, there are at most 8 a second, and each round has its five quiet seconds.
      expect(frames.length).toBeGreaterThan(3 * 34);
      expect(frames.length).toBeLessThanOrEqual(3 * 38);
      expect(frames.every((f, i) => f !== frames[i - 1])).toBe(true);
      expect(at.filter((ms, i) => ms - at[i - 1] > 4700).length).toBeGreaterThanOrEqual(2);
    }
    daemon.meetingLive.mockResolvedValue({ window: "Platform sync", started_at: new Date().toISOString() });
    send({ type: "recording", text: "on" });
    await go(4200);
    frames.length = 0;
    await go(4000);
    expect(frames.length).toBe(0);
    HTMLCanvasElement.prototype.getContext = getContext;
  });
});

it("keeps the amber of what waits breathing between two lights", async () => {
  let drawn = 0;
  const { getContext } = HTMLCanvasElement.prototype;
  await bar({ list: [row("job:a", "Ship it?", { asks: false })] });
  HTMLCanvasElement.prototype.getContext = (() => (drawn++, null)) as never;
  await go(6000);
  drawn = 0;
  await go(3000);
  expect(drawn).toBeGreaterThan(20);
  HTMLCanvasElement.prototype.getContext = getContext;
});

describe("the pill asking by itself", () => {
  const now = () => new Date(Date.now() + 1000).toISOString();
  const fresh = (id: string, over: Partial<WorkRow> = {}) => row(id, `Ship ${id}?`, { last_at: now(), ...over });
  const asks = () => (line() === "asks" ? one(".asks h1")?.textContent : undefined);

  it("grows for something new with an answer ready, without the keyboard, folds back to its light, and comes once", async () => {
    const { daemon, did, work } = await bar();
    await work([]);
    await work([fresh("job:a")], ["Ship", "Hold"]);
    expect([asks(), isOpen(), all(".asks .row button").map((b) => b.textContent), did.includes("raise")]).toEqual(["Ship job:a?", false, ["Ship", "Hold", "Not now"], false]);
    // It takes no press at first, since the owner may have been about to press what is under it.
    press("Ship");
    expect(asks()).toBe("Ship job:a?");
    // It is held until it folds, whatever comes meanwhile.
    await work([fresh("job:b"), fresh("job:a")], ["Ship"]);
    expect(asks()).toBe("Ship job:a?");
    pointer("pointerenter");
    await go(60_000);
    expect(asks()).toBe("Ship job:a?");
    pointer("pointerleave");
    await go(3900);
    expect(asks()).toBe("Ship job:a?");
    await go(200);
    expect([line(), pictures()]).toEqual(["waits", ["rest"]]);
    await work();
    await go(10 * 60_000);
    expect(line()).toBe("waits");
    expect(daemon.jobAnswer).not.toHaveBeenCalled();
  });

  it("folds by itself also when an earlier leaving of the pointer was never told", async () => {
    const { work } = await bar();
    await work([]);
    pointer("pointerenter");
    await work([fresh("job:a")], ["Ship"]);
    expect(asks()).toBe("Ship job:a?");
    await go(10_100);
    expect(asks()).toBeUndefined();
  });

  it("leaves words begun for one session with that one when another asks to be answered in words", async () => {
    const { hotkey, work } = await bar({ list: [row("job:a", "Ship a?")] });
    await hotkey();
    press("Answer in words");
    await go();
    type("after lunch");
    await hotkey();
    await work([fresh("job:b"), row("job:a", "Ship a?")]);
    await go(3000);
    expect(asks()).toBe("Ship job:b?");
    press("Answer in words");
    await go();
    expect([isOpen(), line(), one(".to")?.textContent, field()?.value]).toEqual([true, "open", "To a:", "after lunch"]);
  });

  it("does what its button says, with the wait in which it can be taken back, and a press beside the buttons opens the bar on it", async () => {
    const { daemon, work } = await bar({ list: [row("job:old", "Old?")] });
    await work([row("job:old", "Old?"), fresh("job:a")], ["Ship"]);
    await go(1000);
    press("Ship");
    expect([line(), said(), button("Undo") !== undefined]).toEqual(["sending", "Sending to a: Ship", true]);
    await go(3100);
    expect(daemon.jobAnswer.mock.calls).toEqual([["a", "Ship", "Ship job:a?"]]);
    await go(180_000);
    await work([row("job:old", "Old?"), fresh("job:c")], ["Ship"]);
    await go(2000);
    expect(asks()).toBe("Ship job:c?");
    flushSync(() => one(".asks")!.click());
    expect([isOpen(), head()]).toEqual([true, "Ship job:c?"]);
  });

  it("does not come for what can only be opened, for what was there before, or for what a first scan finds late", async () => {
    const { work, notice } = await bar({ list: [fresh("job:old")], replies: ["Ship"] });
    expect(line()).toBe("waits");
    const session = (id: string, over: Partial<WorkRow>) => fresh(`session:${id}`, { asks: false, resume: "x", dir: "/d", ...over });
    await work([fresh("job:old"), session("a", {})], ["Ship"]);
    expect(line()).toBe("waits");
    await work([fresh("job:old"), session("b", { say: true, asks: false, last_at: new Date(Date.now() - 60_000).toISOString() })], ["Ship"]);
    expect(line()).toBe("waits");
    notice("Morning brief", { actions: [{ key: "default", label: "Open in June" }] });
    await go();
    expect(line()).toBe("notice");
    // The same session with an answer to press does.
    await work([session("c", { say: true })], ["Ship"]);
    expect(asks()).toBe("Ship session:c?");
  });

  it("asks a session's question that has no answer ready, and gives the line and the keyboard to the owner's own words", async () => {
    const { daemon, did, work } = await bar();
    await work([]);
    const list = paged([fresh("session:tide", { asks: false, say: true, resume: "x", dir: "/d", question: "Which name should the table have?" })]);
    list.page.parts[0].text = "The tide table";
    daemon.workList.mockResolvedValue(list as never);
    await work();
    expect([asks(), one(".asks .about")?.textContent, all(".asks .row button").map((b) => b.textContent)]).toEqual(["The tide table", "Which name should the table have?", ["Answer in words", "Not now"]]);
    await go(1000);
    did.length = 0;
    press("Answer in words");
    await go();
    expect([isOpen(), one(".to")?.textContent, document.activeElement === field(), did.includes("raise")]).toEqual([true, "To tide:", true, true]);
    type("Harbour tides");
    enter();
    await go(3100);
    expect(daemon.post).toHaveBeenCalledWith("/work/session%3Atide/say", expect.objectContaining({ text: "Harbour tides" }));
  });

  it("does not come in a call, while June talks or while the owner is busy, and comes after", async () => {
    let at = { x: 960, y: 60 };
    const { daemon, store, send, work } = await bar({ stored: { "june-bar-hides": "calls" }, shell: { pointer: async () => at } });
    await work([]);
    daemon.meetingLive.mockResolvedValue({ window: "Platform sync", started_at: new Date().toISOString() });
    send({ type: "recording", text: "on" });
    await work([fresh("job:a")], ["Ship"]);
    await go(5000);
    expect([asks(), one("#surface")!.hidden]).toEqual([undefined, true]);
    const { send: put } = await import("./june");
    flushSync(() => store.dispatch(put({ kind: "voiceOn", id: "v1" })));
    daemon.meetingLive.mockResolvedValue(null);
    send({ type: "recording", text: "off" });
    await go(5000);
    expect(line()).toBe("voice");
    const owner = (idle_ms: number, full_screen = false) => daemon.presence.mockResolvedValue({ idle_ms, full_screen });
    flushSync(() => store.dispatch(put({ kind: "voiceOff" })));
    // The pointer is where it would grow, a key or a click came within two seconds, or a film fills the screen.
    for (const [over, ms, full] of [[true, 9000, false], [false, 1500, false], [false, 9000, true]] as const) {
      at = over ? { x: 960 - 194, y: 60 } : { x: 960, y: 700 };
      owner(ms, full);
      await go(5000);
      expect(line()).toBe("waits");
    }
    owner(9000);
    await go(2000);
    expect(asks()).toBe("Ship job:a?");
  });

  it("only lights up where the owner's hands or the pointer cannot be seen", async () => {
    for (const blind of ["hands", "pointer", "no pointer"]) {
      const { daemon, work } = await bar({ shell: blind === "hands" ? {} : { pointer: blind === "pointer" ? async () => Promise.reject(new Error("no")) : undefined } });
      await work([]);
      if (blind === "hands") daemon.presence.mockResolvedValue(null);
      await work([fresh("job:a")], ["Ship"]);
      await go(5000);
      expect([blind, line()]).toEqual([blind, "waits"]);
      // It is not asked about over and over.
      expect(daemon.presence).toHaveBeenCalledTimes(1);
      end();
      vi.useRealTimers();
    }
  });

  it("keeps what came while nobody was there for their return, and then asks the first", async () => {
    const { daemon, work } = await bar();
    await work([]);
    const owner = (idle_ms: number) => daemon.presence.mockResolvedValue({ idle_ms, full_screen: false });
    owner(61_000);
    await work([fresh("job:b")], ["Ship"]);
    await go(8 * 60_000);
    await work([fresh("job:a"), fresh("job:b")], ["Ship"]);
    await go(3600_000);
    expect(line()).toBe("waits");
    owner(300);
    await go(4000);
    expect(line()).toBe("waits");
    owner(2300);
    await go(2000);
    expect(asks()).toBe("Ship job:a?");
    await go(10 * 60_000);
    expect(line()).toBe("waits");
  });

  it("does not grow when no answer comes on what the owner has in front of them", async () => {
    const { daemon, work } = await bar();
    daemon.presence.mockImplementation(async (item?: string) => (item ? null : { idle_ms: 5000, full_screen: false }));
    await work([]);
    await work([fresh("job:a")], ["Ship"]);
    await go(60_000);
    expect([line(), asks()]).toEqual(["waits", undefined]);
  });

  it("does not grow for what the owner has in front of them, and still does for the next thing", async () => {
    const { daemon, work } = await bar();
    daemon.presence.mockImplementation(async (item?: string) => ({ idle_ms: 5000, full_screen: false, hush: item === "job:here" }));
    await work([]);
    await work([fresh("job:here")], ["Ship"]);
    await go(60_000);
    expect([line(), asks()]).toEqual(["waits", undefined]);
    await work([fresh("job:here"), fresh("job:b")], ["Ship"]);
    expect(asks()).toBe("Ship job:b?");
  });

  it("grows at most once in three minutes, and what came in between only lights up", async () => {
    const { work } = await bar();
    await work([]);
    const list: WorkRow[] = [];
    const grew: (string | null | undefined)[] = [];
    for (let i = 0; i < 8; i++) {
      list.push(fresh(`job:${i}`));
      await work([...list], ["Ship"]);
      await go(25_000);
    }
    const count = async (id: string) => {
      list.push(fresh(id));
      await work([...list], ["Ship"]);
      await go(2000);
      grew.push(asks());
      await go(12_000);
      expect(asks()).toBeUndefined();
    };
    // The eighth came at 175 s and the next at 200 s.
    await count("job:8");
    await count("job:9");
    await go(180_000);
    await count("job:10");
    expect(grew).toEqual(["Ship job:8?", undefined, "Ship job:10?"]);
  });

  it("folds when it shrank from under a pointer that lay still, which is told of no leaving", async () => {
    let height = 78;
    const { work, store } = await bar();
    const looks = vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(() => ({ left: 0, top: 8, right: 384, bottom: 8 + height, width: 384, height }) as DOMRect);
    await work([]);
    await work([fresh("job:a")], ["Ship"]);
    await go(1000);
    const ship = button("Ship")!;
    pointer("pointerenter");
    real = { x: 740, y: 102 };
    await go();
    // jsdom's own pointer events carry no place.
    for (const type of ["pointermove", "pointerdown", "pointerup", "click"]) flushSync(() => ship.dispatchEvent(new MouseEvent(type, { bubbles: true, clientX: 40, clientY: 70 })));
    await go();
    resized();
    expect(store.getState().over).toBe(true);
    height = 36;
    resized();
    expect(store.getState().over).toBe(false);
    real = AWAY;
    await go(180_000);
    await work([fresh("job:b")], ["Ship"]);
    await go(2000);
    expect(asks()).toBe("Ship job:b?");
    await go(10_000);
    expect(asks()).toBeUndefined();
    looks.mockRestore();
  });

  it("does not open for a pointer that only passed by, also when its leaving is never told", async () => {
    const { store } = await bar({ list: [row("job:a", "Ship a?")] });
    for (const stays of [false, true]) {
      pointer("pointerenter");
      await go(100);
      if (!stays) real = AWAY;
      await go(1000);
      expect([isOpen(), store.getState().over]).toEqual([stays, stays]);
    }
  });

  it("closes an open bar when the pointer came and its leaving is never told", async () => {
    const { store } = await bar({ list: [row("job:a", "Ship a?")] });
    pointer("pointerenter");
    await go(400);
    pointer("pointerleave");
    pointer("pointerenter");
    await go(100);
    real = AWAY;
    await go(1000);
    expect([isOpen(), store.getState().over]).toEqual([false, false]);
  });

  it("knows the pointer while it goes on moving, with one question to the desktop at a time", async () => {
    let [open, most, asked] = [0, 0, 0];
    const { store } = await bar({ shell: { pointer: async () => {
      [open, asked] = [open + 1, asked + 1];
      most = Math.max(most, open);
      await new Promise((r) => setTimeout(r, 30));
      open--;
      return ON;
    } } });
    asked = 0;
    pointer("pointerenter");
    for (let i = 0; i < 10; i++) {
      fireEvent.pointerMove(one("#surface")!);
      await go(10);
    }
    expect([store.getState().over, most, asked]).toEqual([true, 1, 1]);
  });

  it("folds after a pointer that was on it and left untold", async () => {
    const { work } = await bar();
    await work([]);
    await work([fresh("job:a")], ["Ship"]);
    await go(2000);
    expect(asks()).toBe("Ship job:a?");
    pointer("pointerenter");
    await go(20_000);
    expect(asks()).toBe("Ship job:a?");
    real = AWAY;
    await go(6000);
    expect(asks()).toBeUndefined();
  });

  it("folds although the page is told of a pointer that is not there, and stays for one that comes", async () => {
    let at = { x: 960, y: 900 };
    const { work } = await bar({ shell: { pointer: async () => at } });
    const looks = vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(() => ({ left: 68, top: 8, right: 452, bottom: 86, width: 384, height: 78 }) as DOMRect);
    await work([]);
    await work([fresh("job:a")], ["Ship"]);
    pointer("pointerenter");
    await go(9000);
    expect(asks()).toBe("Ship job:a?");
    await go(1100);
    expect(asks()).toBeUndefined();
    await go(180_000);
    await work([fresh("job:b")], ["Ship"]);
    await go(2000);
    pointer("pointerenter");
    // It comes later, of which the page is told as a move only.
    at = { x: 960, y: 90 };
    fireEvent.pointerMove(one("#surface")!);
    await go(60_000);
    expect(asks()).toBe("Ship job:b?");
    looks.mockRestore();
  });

  it("looks whether it may at most every two seconds, and only while something new waits", async () => {
    const { daemon, work } = await bar();
    await work([]);
    await go(50_000);
    expect(daemon.presence).not.toHaveBeenCalled();
    daemon.presence.mockResolvedValue({ idle_ms: 100, full_screen: false });
    for (let i = 0; i < 100; i++) {
      await work([fresh("job:a"), fresh("job:b", { question: `Ship ${i}?` })], ["Ship"]);
      await go(100);
    }
    expect(daemon.presence.mock.calls.length).toBeGreaterThan(3);
    // One of them asks whether anybody is there at all, for the light.
    expect(daemon.presence.mock.calls.length).toBeLessThanOrEqual(7);
  });

  it("asks a notice's own question, and Escape folds it", async () => {
    const { notice, daemon } = await bar();
    notice("Record this call?", { kind: "call", id: "7", actions: [{ key: "record", label: "Record" }], expires: new Date(Date.now() + 60_000).toISOString() });
    await go();
    expect([asks(), all(".asks .row button").map((b) => b.textContent)]).toEqual(["Record this call?", ["Record", "Dismiss"]]);
    fireEvent.keyDown(document.body, { key: "Escape" });
    await go();
    expect([line(), said()]).toEqual(["notice", "Record this call?"]);
    expect(daemon.post).not.toHaveBeenCalled();
  });
});

describe("what the pill says", () => {
  it("says why a job failed when it grows for it", async () => {
    const { daemon, work } = await bar();
    await work([]);
    const list = paged([row("job:x", "It ran out of its hour.", { asks: false })]);
    Object.assign(list.page.parts[0], { text: "The currency change", offer: { kind: "job", label: "Go on", goal: "The currency change", dir: "" } });
    daemon.workList.mockResolvedValue(list as never);
    await work();
    expect([one(".asks h1")?.textContent, one(".asks .about")?.textContent, button("Go on") !== undefined]).toEqual(["The currency change", "It ran out of its hour.", true]);
  });

  it("offers a prepared reply that did not go once more, but not one that is gone or reads otherwise by now", async () => {
    for (const [now, offered] of [["Yes, at one.", true], ["Yes, at two.", false], ["", false]] as const) {
      const { daemon, listed, work } = await bar();
      const draft = (text: string) => [row("draft:1", "Lunch?", { draft: text, asks: false, last_at: new Date(Date.now() + 5000).toISOString() })];
      await work([]);
      await work(draft("Yes, at one."));
      await go(1000);
      daemon.draftPress.mockResolvedValue(undefined);
      press("Send");
      listed(now ? draft(now) : []);
      await go(3100);
      expect([now, line(), button("Try again") !== undefined]).toEqual([now, "trouble", offered]);
      end();
      vi.useRealTimers();
    }
  });

  it("counts one job as one", async () => {
    const { code } = await bar();
    for (const [id, state] of [["a", "running"], ["b", "running"], ["a", "done"]]) code(id, state);
    await go(5000);
    expect(words()).toContain("1 job running");
  });
});

describe("the light at rest", () => {
  it("stops when nobody has touched the machine for some minutes, and moves again within two seconds of their return", async () => {
    const { daemon } = await bar();
    let drawn = 0;
    const real = HTMLCanvasElement.prototype.getContext;
    HTMLCanvasElement.prototype.getContext = (() => (drawn++, null)) as never;
    const each = async (ms: number) => ((drawn = 0), await go(ms), drawn);
    expect(await each(50_000)).toBeGreaterThan(180);
    daemon.presence.mockResolvedValue({ idle_ms: 181_000, full_screen: false });
    await go(60_000);
    expect(await each(60_000)).toBe(0);
    daemon.presence.mockResolvedValue({ idle_ms: 100, full_screen: false });
    await go(2000);
    expect(await each(1000)).toBeGreaterThan(5);
    HTMLCanvasElement.prototype.getContext = real;
  });
});

describe("where the window takes presses", () => {
  it("is the surface as it is seen, in every frame of its growing and shrinking", async () => {
    const rects: string[] = [];
    let seen = { left: 317, top: 8, width: 86, height: 16 };
    const shell = { bar: { monitor: async () => null, clickable: async (rect: number[]) => rects.push(rect.join()) > 0 } } as unknown as Partial<Shell>;
    const { store } = await bar({ shell });
    const looks = vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(() => seen as DOMRect);
    const { wireWindow } = await import("./shell");
    const fit = wireWindow(store, { win: { show: async () => {} } as never, raise: async () => {}, onToggle: () => {}, ...shell } as Shell);
    await go();
    rects.length = 0;
    for (const [width, height] of [[200, 60], [480, 115], [438, 108], [300, 50], [86, 16], [86, 16]]) {
      seen = { left: (720 - width) / 2, top: 8, width, height };
      fit();
    }
    expect(rects).toEqual(["260,8,200,60", "120,8,480,115", "141,8,438,108", "210,8,300,50", "317,8,86,16"]);
    looks.mockRestore();
  });
});

describe("a second click", () => {
  /** A real press at a button: down, up and the click after it. */
  const click = (el: HTMLElement) => flushSync(() => (fireEvent.pointerDown(el, { button: 0 }), fireEvent.pointerUp(el, { button: 0 }), fireEvent.click(el, { detail: 1 })));

  it("does nothing to what the first put in its place, and Undo works from then on", async () => {
    const { daemon, hotkey, work } = await bar();
    await work([]);
    await work([row("job:a", "Ship it?")], ["Ship"]);
    await go(1000);
    click(button("Ship")!);
    // Whatever has come up under the pointer: the way to take it back, or the pill itself.
    for (const el of [button("Undo")!, one("#line")!, button("Undo")!]) {
      click(el);
      await go(120);
      expect([line(), isOpen()]).toEqual(["sending", false]);
    }
    // One that goes down too early does nothing when it comes up later.
    fireEvent.pointerDown(button("Undo")!, { button: 0 });
    await go(100);
    flushSync(() => (fireEvent.pointerUp(button("Undo")!, { button: 0 }), fireEvent.click(button("Undo")!, { detail: 1 })));
    await go();
    expect(line()).toBe("sending");
    fireEvent.pointerDown(button("Undo")!, { button: 0 });
    await go(3000);
    expect([line(), daemon.jobAnswer.mock.calls.length]).toEqual(["sending", 0]);
    flushSync(() => (fireEvent.pointerUp(button("Undo")!, { button: 0 }), fireEvent.click(button("Undo")!, { detail: 1 })));
    await go();
    expect([isOpen(), head()]).toEqual([true, "Ship it?"]);
    await hotkey();
    await go(4000);
    expect(daemon.jobAnswer).not.toHaveBeenCalled();
  });

  it("does not fall through to the window below while the pill shrinks", async () => {
    const rects: string[] = [];
    let seen = { left: 141, top: 8, width: 438, height: 108 };
    const { store, work } = await bar({ shell: { bar: { monitor: async () => ({ position: { x: 0, y: 0 }, size: { width: 1920, height: 1080 }, scaleFactor: 1 }), clickable: async (rect) => rects.push(rect.join()) > 0 } } });
    const looks = vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(() => seen as DOMRect);
    await work([]);
    await work([row("job:a", "Ship it?")], ["Ship"]);
    await go(1000);
    expect([line(), rects.pop()]).toEqual(["asks", "141,8,438,108"]);
    click(button("Ship")!);
    seen = { left: 182, top: 8, width: 356, height: 46 };
    // Anything that fits the window again meanwhile keeps the size.
    flushSync(() => store.dispatch({ type: "none" }));
    window.dispatchEvent(new Event("resize"));
    expect(rects.pop()).toBe("141,8,438,108");
    await go(SETTLED);
    expect(rects.pop()).toBe("182,8,356,46");
    looks.mockRestore();
  });
});
