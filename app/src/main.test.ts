/** @vitest-environment jsdom */
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { LogicalSize, PhysicalPosition, PhysicalSize } from "@tauri-apps/api/dpi";
import type { DaemonEvent } from "./shared/wire";
import type { MonitorLike, WinLike } from "./winplace";

// jsdom does not implement matchMedia at all; main.ts reads prefers-reduced-motion at module load.
if (!window.matchMedia) {
  window.matchMedia = ((query: string) =>
    ({
      matches: false,
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    }) as unknown as MediaQueryList) as typeof window.matchMedia;
}

/** The work list as the daemon answers it when June has a line for every row and each of them needs the owner. */
const paged = <T extends { id: string; question: string }>(items: T[], replies: string[] | null = null) => ({ headline: { ask: null }, items, page: { lead: "", bar: "", needs: items.map((i) => i.id), parts: items.map((i) => ({ item: i.id, tier: "now", text: i.question, replies, offer: null })) } });

// The daemon itself is not what this test is about: probe resolves true so the ask goes down the live path, and ask() never resolves, so the turn stays "asking" for as long as the test needs it to.
vi.mock("./daemon", () => ({
  setPort: vi.fn(),
  setToken: vi.fn(),
  probe: vi.fn().mockResolvedValue(true),
  events: vi.fn(() => () => {}),
  context: vi.fn().mockResolvedValue(null),
  matters: vi.fn().mockResolvedValue(null),
  meetingLive: vi.fn().mockResolvedValue(null),
  meetingStop: vi.fn(),
  workList: vi.fn().mockResolvedValue(null),
  codeStart: vi.fn(),
  startDictation: vi.fn(),
  draftPress: vi.fn(),
  jobAnswer: vi.fn(),
  jobStop: vi.fn(),
  ask: vi.fn().mockReturnValue(new Promise(() => {})),
  // The real post, minus the base URL and the token, so a test sees each call on the stubbed fetch.
  post: vi.fn(async (path: string, body?: unknown) => {
    try {
      return await fetch(path, { method: "POST", body: body === undefined ? undefined : JSON.stringify(body) });
    } catch {
      return null;
    }
  }),
  voiceStart: vi.fn(),
  voiceStatus: vi.fn().mockResolvedValue(null),
  voiceStop: vi.fn(),
  actStart: vi.fn().mockReturnValue(new Promise(() => {})),
  actPauseResume: vi.fn(),
}));

// What the daemon puts on a task notice: the same five buttons its desktop banner offers (noticeActions in internal/proactive/notify.go).
const TASK_ACTIONS = [
  { key: "default", label: "Open in June" },
  { key: "done", label: "Done" },
  { key: "hour", label: "In an hour" },
  { key: "evening", label: "This evening" },
  { key: "tomorrow", label: "Tomorrow" },
];

// A fresh notice is a card with its answers on it: the user deals with it where it appears instead of going to the app window or to a desktop banner asking the same thing.
describe("a notice card carries its own buttons", () => {
  beforeEach(() => {
    vi.resetModules();
    document.body.innerHTML = `<div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div>`;
  });

  it("uses '-' for a notice with no row of its own, the way the daemon's route expects", async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(null, { status: 200 }));
    vi.stubGlobal("fetch", fetchMock);
    try {
      const { dispatch, wireWindow } = await import("./main");
      wireWindow({ ...fakeShell().shell, bar: { monitor: async () => null, clickable: async () => true } });
      await new Promise((r) => setTimeout(r, 0));
      dispatch({ kind: "notice", notice: { title: "Morning brief", body: "Nothing urgent.", place: "", id: "", kind: "brief", actions: TASK_ACTIONS } });
      document.getElementById("bar")!.click();
      document.querySelector<HTMLButtonElement>('#box button.na[data-act="done"]')!.click();
      expect(fetchMock.mock.calls.some(([url]) => String(url).endsWith("/notices/brief/-/action"))).toBe(true);
    } finally {
      vi.unstubAllGlobals();
    }
  });

});

/** A WinLike and a Desktop that record what they were asked to do, so the whole Tauri path — the show, the sizing and the thread cap — can be driven headless. Under jsdom getCurrentWindow() throws, so none of it used to be reachable from a test at all. Input: the window's own scale factor and the monitor's. Output: the shell to hand wireWindow, the call log, and a way to fire the toggle hotkey. */
function fakeShell(winScale = 1, monitorScale = 1) {
  const calls: string[] = [];
  let visible = false;
  let toggle: () => void = () => {};
  const win: WinLike = {
    async isVisible() {
      return visible;
    },
    async show() {
      visible = true;
      calls.push("show");
    },
    async hide() {
      visible = false;
      calls.push("hide");
    },
    async setPosition(pos: PhysicalPosition) {
      calls.push(`setPosition(${pos.x},${pos.y})`);
    },
    async setSize(size: LogicalSize | PhysicalSize) {
      calls.push(`setSize(${size.width}x${size.height})`);
    },
    async scaleFactor() {
      return winScale;
    },
  };
  // One 1920x1080 monitor with a 32px top bar and no dock, the same screen winplace.test.ts places against.
  const screen: MonitorLike = {
    position: { x: 0, y: 0 },
    size: { width: 1920, height: 1080 },
    workArea: { position: { x: 0, y: 32 }, size: { width: 1920, height: 1048 } },
    scaleFactor: monitorScale,
  };
  return {
    calls,
    screen,
    shell: {
      win,
      raise: async () => {
        calls.push("raise");
      },
      onToggle: (run: () => void) => {
        toggle = run;
      },
    },
    pressHotkey: () => toggle(),
  };
}

describe("the window the hotkey shows", () => {
  beforeEach(async () => {
    vi.resetModules();
    vi.clearAllMocks();
    const { probe } = await import("./daemon");
    vi.mocked(probe).mockResolvedValue(true);
    document.body.innerHTML = `<div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div>`;
    document.body.style.removeProperty("--thread-max");
    document.body.className = "";
  });

  // The show used to await the context read, which goes through AT-SPI and can block for seconds; a wedged read made the hotkey look dead.
  it("shows without waiting for the context read to answer", async () => {
    const { context } = await import("./daemon");
    vi.mocked(context).mockReturnValue(new Promise(() => {}));
    const { wireWindow } = await import("./main");
    const { shell, calls, pressHotkey } = fakeShell();
    wireWindow(shell);

    // The daemon does not answer, and the window is still raised for the first keys.
    const { probe } = await import("./daemon");
    vi.mocked(probe).mockReturnValue(new Promise(() => {}));
    pressHotkey();
    await vi.waitFor(() => expect(calls).toContain("raise"));
    expect(calls.indexOf("show")).toBeLessThan(calls.indexOf("raise"));
    vi.mocked(probe).mockResolvedValue(true);
  });

  // The probe gives the daemon 500ms; a daemon mid-decode can miss that and still be there, and the card turning to "Not connected" sends the next question to the offline sentence instead of to the daemon.
  it("keeps the daemon up through one missed probe and gives up on the second", async () => {
    const { probe } = await import("./daemon");
    const { wireWindow } = await import("./main");
    const { shell, pressHotkey } = fakeShell();
    wireWindow(shell);
    const canTalk = () => document.querySelector("#box .talk") !== null;

    vi.mocked(probe).mockResolvedValue(false);
    pressHotkey();
    await vi.waitFor(() => expect(probe).toHaveBeenCalledTimes(2));
    expect(canTalk()).toBe(true);

    // Close, then open again: the second miss in a row is the one that is believed.
    pressHotkey();
    pressHotkey();
    await vi.waitFor(() => expect(probe).toHaveBeenCalledTimes(3));
    await vi.waitFor(() => expect(canTalk()).toBe(false));

    // The box says so, and a question typed now stays in the field.
    const { ask } = await import("./daemon");
    expect(document.querySelector("#box h1")?.textContent).toContain("June is not running");
    const field = document.querySelector<HTMLInputElement>("#box input")!;
    field.value = "what is on my screen";
    document.querySelector("#box form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    expect(field.value).toBe("what is on my screen");
    expect(ask).not.toHaveBeenCalled();
  });

  it("places the window once where clicks pass, and ends where the presses say however fast they come", async () => {
    document.body.innerHTML = `<div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div>`;
    const { wireWindow, REVEAL_MS } = await import("./main");
    const { shell, calls, pressHotkey, screen } = fakeShell();
    let conceal: (hiding: boolean) => void = () => {};
    const release = vi.fn(async () => {});
    wireWindow({ ...shell, release, onConceal: (run) => (conceal = run), bar: { monitor: async () => screen, clickable: async () => true } });
    // Centred on the 1920 wide screen, right under its 32px top bar, as tall as the work area.
    const once = ["setSize(720x1048)", "setPosition(600,32)", "show"];
    await vi.waitFor(() => expect(calls).toEqual(once));

    // A resting bar stays in the picture.
    conceal(true);
    expect(document.body.style.opacity).toBe("");

    for (let i = 0; i < 51; i++) pressHotkey();
    // The hotkey opens and closes the box, so an odd number of presses leaves it open.
    await vi.waitFor(() => expect(document.body.classList.contains("boxed")).toBe(true));
    // The box opened while the picture was still being taken, so it left at once, without being told again.
    expect(document.body.style.opacity).toBe("0");
    conceal(false);
    expect(document.body.style.opacity).toBe("");
    // A picture whose end is never told lets the hover come back by itself.
    vi.useFakeTimers();
    conceal(true);
    expect(document.body.style.opacity).toBe("0");
    vi.advanceTimersByTime(REVEAL_MS - 1);
    expect(document.body.style.opacity).toBe("0");
    vi.advanceTimersByTime(1);
    expect(document.body.style.opacity).toBe("");
    vi.useRealTimers();
    conceal(true);
    expect(document.body.style.opacity).toBe("0");
    conceal(false);
    pressHotkey();
    await vi.waitFor(() => expect(document.body.classList.contains("boxed")).toBe(false));
    expect(release).toHaveBeenCalled();
    expect(calls.filter((c) => c !== "raise")).toEqual(once);
  });

  it("says on the pill why an answer to a session did not go, and keeps the unsent words only with that session", async () => {
    document.body.innerHTML = `<div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div>`;
    localStorage.clear();
    vi.stubGlobal("fetch", vi.fn(async (url: unknown) => (String(url).endsWith("/say") ? new Response("The session has moved on, so nothing was sent.", { status: 409 }) : new Response(null, { status: 204 }))));
    const { workList } = await import("./daemon");
    const { wireWindow } = await import("./main");
    const { shell } = fakeShell();
    let emit: (ev: DaemonEvent) => void = () => {};
    wireWindow({ ...shell, onDaemonEvent: (run) => (emit = run), bar: { monitor: async () => null, clickable: async () => true } });
    const bar = document.getElementById("bar") as HTMLElement;
    const session = { id: "session:s", title: "Tide", question: "Merge it?", dir: "", state: "needs_you", source: "session", say: true };
    const other = { id: "job:b", title: "Parser", question: "Ship B?", dir: "", state: "needs_you", source: "job", asks: true };
    vi.mocked(workList).mockResolvedValue(paged([session, other]));
    emit({ id: "work", type: "work", detail: JSON.stringify({ needs_you: 2, ask: null }) } as DaemonEvent);
    bar.click();
    const box = document.getElementById("box") as HTMLElement;
    await vi.waitFor(() => expect(box.querySelector("h1")?.textContent).toBe("Merge it?"));
    box.querySelector("input")!.value = "yes, merge";
    // The session is gone from the list by the time the refusal is read.
    vi.mocked(workList).mockResolvedValue(paged([other]));
    box.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    await vi.waitFor(() => expect([bar.dataset.state, bar.querySelector(".words")?.textContent]).toEqual(["told", "The session has moved on, so nothing was sent."]));
    await vi.waitFor(() => expect(box.querySelector("h1")?.textContent).toBe("Ship B?"));
    expect(box.querySelector("input")!.value).toBe("");
    vi.mocked(workList).mockResolvedValue(null);
    vi.unstubAllGlobals();
  });

  it("allows what a session was refused with its own press, never as words", async () => {
    document.body.innerHTML = `<div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div>`;
    localStorage.clear();
    const sent: [string, unknown][] = [];
    vi.stubGlobal("fetch", vi.fn(async (url: unknown, init?: RequestInit) => (sent.push([String(url), init?.body]), new Response(null, { status: 204 }))));
    const { workList } = await import("./daemon");
    const { wireWindow } = await import("./main");
    const { shell } = fakeShell();
    let emit: (ev: DaemonEvent) => void = () => {};
    wireWindow({ ...shell, onDaemonEvent: (run) => (emit = run), bar: { monitor: async () => null, clickable: async () => true } });
    const question = "It wants to run this, and needs your yes:\nrm -r labels";
    vi.mocked(workList).mockResolvedValue(paged([{ id: "session:s", title: "Tide", question, dir: "", state: "needs_you", source: "session", say: true, allow: true }]));
    emit({ id: "work", type: "work", detail: JSON.stringify({ needs_you: 1, ask: null }) } as DaemonEvent);
    document.getElementById("bar")!.click();
    const box = document.getElementById("box") as HTMLElement;
    await vi.waitFor(() => expect(box.querySelector('[data-act="allow"]')?.textContent).toBe("Allow"));
    (box.querySelector('[data-act="allow"]') as HTMLElement).click();
    await vi.waitFor(() => expect(sent.find(([url]) => url.endsWith("/work/session%3As/allow"))?.[1]).toBe(JSON.stringify({ question })));
    expect(sent.some(([url]) => url.endsWith("/say"))).toBe(false);
    vi.mocked(workList).mockResolvedValue(null);
    vi.unstubAllGlobals();
  });

  it("settles at the first key what the words in the box are for", async () => {
    document.body.innerHTML = `<div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div>`;
    localStorage.clear();
    const { jobAnswer, ask: daemonAsk, workList } = await import("./daemon");
    vi.mocked(daemonAsk).mockClear();
    vi.mocked(jobAnswer).mockClear().mockResolvedValue(true);
    const { wireWindow } = await import("./main");
    const { shell } = fakeShell();
    let emit: (ev: DaemonEvent) => void = () => {};
    wireWindow({ ...shell, onDaemonEvent: (run) => (emit = run), bar: { monitor: async () => null, clickable: async () => true } });
    const bar = document.getElementById("bar") as HTMLElement;
    const ask = { id: "job:a", title: "Fix login", question: "Ship <it>?", dir: "/x/june" };
    vi.mocked(workList).mockResolvedValue(paged([{ ...ask, state: "needs_you", source: "job", asks: true }]));
    await vi.waitFor(() => {
      emit({ id: "work", type: "work", detail: JSON.stringify({ needs_you: 1, ask, ping: false }) } as DaemonEvent);
      expect(bar.dataset.state).toBe("ask");
    });
    bar.click();
    const box = document.getElementById("box") as HTMLElement;
    await vi.waitFor(() => expect(box.querySelector("input")?.placeholder).toBe("Your answer"));
    // The first key is typed under the job's question; then a card takes the box, and the words still answer the job.
    box.querySelector("input")!.value = "y";
    box.querySelector("input")!.dispatchEvent(new Event("input", { bubbles: true }));
    emit({ id: "notice", type: "notice", notice: { title: "The brief is ready", body: "", place: "", id: "", kind: "brief" } } as unknown as DaemonEvent);
    box.querySelector("input")!.value = "yes";
    box.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    await vi.waitFor(() => expect(vi.mocked(jobAnswer).mock.calls).toEqual([["a", "yes", "Ship <it>?"]]));
    expect(daemonAsk).not.toHaveBeenCalled();
    vi.mocked(workList).mockResolvedValue(null);
  });

  it("sends nothing when the thing the words were begun under has left the front, and binds them to the one there now", async () => {
    document.body.innerHTML = `<div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div>`;
    localStorage.clear();
    vi.stubGlobal("fetch", vi.fn(async () => new Response(null, { status: 204 })));
    const { jobAnswer, ask: daemonAsk, workList } = await import("./daemon");
    vi.mocked(daemonAsk).mockClear();
    vi.mocked(jobAnswer).mockClear().mockResolvedValue(true);
    const { wireWindow } = await import("./main");
    const { shell } = fakeShell();
    let emit: (ev: DaemonEvent) => void = () => {};
    wireWindow({ ...shell, onDaemonEvent: (run) => (emit = run), bar: { monitor: async () => null, clickable: async () => true } });
    const bar = document.getElementById("bar") as HTMLElement;
    const job = (id: string, question: string) => ({ id: `job:${id}`, title: id, question, dir: "", state: "needs_you", source: "job", asks: true });
    vi.mocked(workList).mockResolvedValue(paged([job("a", "Ship A?"), job("b", "Ship B?")]));
    await vi.waitFor(() => {
      emit({ id: "work", type: "work", detail: JSON.stringify({ needs_you: 2, ask: job("a", "Ship A?"), ping: false }) } as DaemonEvent);
      expect(bar.dataset.state).toBe("ask");
    });
    bar.click();
    const box = document.getElementById("box") as HTMLElement;
    const field = () => box.querySelector("input")!;
    const submit = () => box.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    await vi.waitFor(() => expect(box.querySelector("h1")?.textContent).toBe("Ship A?"));
    field().value = "yes";
    field().dispatchEvent(new Event("input", { bubbles: true }));
    // A is put off, so B is in front with the words still in the field.
    vi.mocked(workList).mockResolvedValue(paged([job("b", "Ship B?")]));
    box.querySelector<HTMLButtonElement>('button[data-act=""]')!.click();
    await vi.waitFor(() => expect(box.querySelector("h1")?.textContent).toBe("Ship B?"));
    field().value = "yes";
    submit();
    await vi.waitFor(() => expect(box.textContent).toContain("no longer in front, so nothing was sent"));
    expect([vi.mocked(jobAnswer).mock.calls.length, field().value]).toEqual([0, "yes"]);
    // The words are B's from here. A newer thing that comes to the top of the list is not drawn over them, so the next Enter still answers B.
    field().dispatchEvent(new Event("input", { bubbles: true }));
    vi.mocked(workList).mockClear().mockResolvedValue(paged([job("c", "Ship C?"), job("b", "Ship B?")]));
    emit({ id: "work", type: "work", detail: JSON.stringify({ needs_you: 2, ask: job("c", "Ship C?"), ping: false }) } as DaemonEvent);
    await vi.waitFor(() => expect(vi.mocked(workList)).toHaveBeenCalled());
    await new Promise((r) => setTimeout(r, 20));
    expect(box.querySelector("h1")?.textContent).toBe("Ship B?");
    submit();
    await vi.waitFor(() => expect(vi.mocked(jobAnswer).mock.calls).toEqual([["b", "yes", "Ship B?"]]));
    expect(daemonAsk).not.toHaveBeenCalled();
    vi.mocked(workList).mockResolvedValue(null);
    vi.unstubAllGlobals();
  });

  it("sends words typed under a question without replies straight to the job, and gives them back when it does not take them", async () => {
    document.body.innerHTML = `<div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div>`;
    localStorage.clear();
    const { jobAnswer, ask: daemonAsk, workList } = await import("./daemon");
    vi.mocked(daemonAsk).mockClear();
    let refuse: (took: boolean) => void = () => {};
    vi.mocked(jobAnswer).mockClear().mockReturnValueOnce(new Promise((r) => (refuse = r))).mockResolvedValue(true);
    const { wireWindow } = await import("./main");
    const { shell } = fakeShell();
    let emit: (ev: DaemonEvent) => void = () => {};
    wireWindow({ ...shell, onDaemonEvent: (run) => (emit = run), bar: { monitor: async () => null, clickable: async () => true } });
    const bar = document.getElementById("bar") as HTMLElement;
    const ask = { id: "job:a", title: "Fix login", question: "Ship <it>?", dir: "/x/june" };
    vi.mocked(workList).mockResolvedValue(paged([{ ...ask, state: "needs_you", source: "job", asks: true }]));
    await vi.waitFor(() => {
      emit({ id: "work", type: "work", detail: JSON.stringify({ needs_you: 1, ask, ping: false }) } as DaemonEvent);
      expect(bar.dataset.state).toBe("ask");
    });
    bar.click();
    const box = document.getElementById("box") as HTMLElement;
    const type = (text: string) => {
      box.querySelector("input")!.value = text;
      box.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    };
    await vi.waitFor(() => expect(box.querySelector("input")?.placeholder).toBe("Your answer"));
    type("yes");
    // More is typed before the job answers. It does not take the first words, so they come back in front of the newer ones with the sentence for it.
    box.querySelector("input")!.value = "and tabs";
    refuse(false);
    await vi.waitFor(() => expect([box.querySelector("input")!.value, box.textContent?.includes("Could not send. Try again.")]).toEqual(["yes and tabs", true]));
    vi.mocked(workList).mockResolvedValue(paged([]));
    type("yes");
    await vi.waitFor(() => expect(box.querySelector(".need")).toBeNull());
    // The box says the answer went out, where a screen reader hears it.
    expect(box.querySelector('[role="status"]')?.textContent).toBe("Sent to Fix login: yes");
    expect(vi.mocked(jobAnswer).mock.calls).toEqual([["a", "yes", "Ship <it>?"], ["a", "yes", "Ship <it>?"]]);
    expect(daemonAsk).not.toHaveBeenCalled();
    vi.mocked(workList).mockResolvedValue(null);
  });

  it("shows a job's question, sends typed words to June with it, and keeps a closed one closed", async () => {
    document.body.innerHTML = `<div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div>`;
    localStorage.clear();
    const { jobAnswer, ask: daemonAsk, context, workList, post } = await import("./daemon");
    vi.mocked(context).mockResolvedValue(null);
    for (let i = 0; i < 3; i++) vi.mocked(daemonAsk).mockRejectedValueOnce(new Error("down"));
    vi.mocked(jobAnswer).mockResolvedValue(true);
    const { wireWindow } = await import("./main");
    const { shell } = fakeShell();
    let emit: (ev: DaemonEvent) => void = () => {};
    wireWindow({ ...shell, onDaemonEvent: (run) => (emit = run), bar: { monitor: async () => null, clickable: async () => true } });
    const bar = document.getElementById("bar") as HTMLElement;
    const ask = { id: "job:a", title: "Fix login", question: "Ship <it>?", dir: "/x/june" };
    const listed = (on = true, replies: string[] | null = null) => vi.mocked(workList).mockResolvedValue(paged(on ? [{ ...ask, state: "needs_you", source: "job", asks: true }] : [], replies));
    // The question has replies to press, and Ctrl+Enter still asks June under it.
    listed(true, ["Ship", "Hold"]);
    const work = () => emit({ id: "work", type: "work", detail: JSON.stringify({ needs_you: 1, ask, ping: false }) } as DaemonEvent);
    await vi.waitFor(() => {
      work();
      expect(bar.dataset.state).toBe("ask");
    });
    expect(bar.querySelector(".words")?.textContent).toBe("Ship <it>?");

    bar.click();
    const box = document.getElementById("box") as HTMLElement;
    await vi.waitFor(() => expect(box.querySelector("h1")?.textContent).toBe("Ship <it>?"));
    listed(false);
    (box.querySelector("input") as HTMLInputElement).value = "yes";
    box.querySelector("input")?.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", ctrlKey: true, bubbles: true, cancelable: true }));
    // The words go to June with what the box said and its item, and never straight to the job.
    await vi.waitFor(() => expect(box.querySelector("h2")?.textContent).toBe("yes"));
    expect(jobAnswer).not.toHaveBeenCalled();
    // June could not be asked, so the words are back in the field and one press sends them to the job.
    await vi.waitFor(() => expect(box.querySelector("[data-direct]")).not.toBeNull());
    expect(box.querySelector("input")!.value).toBe("yes");
    const direct = box.querySelector<HTMLButtonElement>("[data-direct]")!;
    direct.click();
    // A second press on the same button sends nothing more, and the field is empty for what comes next.
    direct.click();
    expect(box.querySelector("input")!.value).toBe("");
    await vi.waitFor(() => expect(box.querySelector(".need")).toBeNull());
    expect(jobAnswer).toHaveBeenCalledTimes(1);
    expect(jobAnswer).toHaveBeenCalledWith("a", "yes", "Ship <it>?");
    expect(box.querySelector("[data-direct]")).toBeNull();

    // The next question has choices to press. Ctrl+Enter asks June under it instead of answering.
    ask.question = "Push it?";
    listed(true, ["Push", "Hold"]);
    await vi.waitFor(() => {
      work();
      expect(box.querySelector("h1")?.textContent).toBe("Push it?");
    });
    expect(box.querySelector("input")!.value).toBe("");
    // Words typed under the new question may go to it, but a follow-up typed after that is June's alone.
    const type = async (text: string, ctrlKey = false) => {
      const field = box.querySelector("input")!;
      field.value = text;
      if (ctrlKey) field.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", ctrlKey, bubbles: true, cancelable: true }));
      else box.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      await vi.waitFor(() => expect(box.querySelector("h2")?.textContent).toBe(text));
      await vi.waitFor(() => expect(box.querySelector("[data-retry]")).not.toBeNull());
    };
    await type("later", true);
    expect(box.querySelector("[data-direct]")).not.toBeNull();
    expect(box.querySelector("input")!.value).toBe("later");
    vi.mocked(daemonAsk).mockRejectedValueOnce(new Error("down"));
    box.querySelector<HTMLButtonElement>("[data-retry]")!.click();
    await vi.waitFor(() => expect(box.querySelector("[data-direct]")).not.toBeNull());
    await type("which project is that?");
    expect(box.querySelector("[data-direct]")).toBeNull();
    expect(box.querySelector("input")!.value).toBe("which project is that?");
    expect(jobAnswer).toHaveBeenCalledTimes(1);
    box.querySelector<HTMLButtonElement>("[data-back]")!.click();
    listed(false);
    box.querySelector<HTMLButtonElement>('button[data-act=""]')!.click();
    expect(box.querySelector(".need")).toBeNull();
    expect(post).toHaveBeenCalledWith("/work/job%3Aa/mark", { mark: "hidden" });
    vi.mocked(workList).mockResolvedValue(null);

    box.querySelector("input")?.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    expect(document.body.classList.contains("boxed")).toBe(false);
  });

  it("sends a draft as it was changed after a wait on the pill, and sends nothing when it is taken back", { timeout: 15000 }, async () => {
    document.body.innerHTML = `<div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div>`;
    localStorage.clear();
    const { workList, draftPress } = await import("./daemon");
    const row = (n: number, source: string) => ({ id: `${source}:${n}`, state: "needs_you", source, title: "Asha", question: `Lunch ${n}?`, draft: source === "draft" ? "Yes, at one." : undefined });
    vi.mocked(workList).mockResolvedValue(paged([row(1, "draft"), row(2, "draft")]));
    // The daemon stores a reply on one line.
    vi.mocked(draftPress).mockClear().mockImplementation(async (_id, _action, reply = "") => reply.replace(/\n/g, " "));
    const { wireWindow } = await import("./main");
    const { shell } = fakeShell();
    wireWindow({ ...shell, bar: { monitor: async () => null, clickable: async () => true } });
    const box = document.getElementById("box") as HTMLElement;
    const press = (key: string) => box.querySelector<HTMLButtonElement>(`button[data-act="${key}"]`)?.click();
    await new Promise((r) => setTimeout(r, 0));
    (document.getElementById("bar") as HTMLElement).click();
    await vi.waitFor(() => expect(box.querySelector("textarea")).not.toBeNull());
    box.querySelector("textarea")!.value = "Yes,\nat two.";
    vi.mocked(workList).mockResolvedValue(paged([{ ...row(1, "draft"), draft: "Yes, at two." }, row(2, "draft")]));
    press("send");
    await vi.waitFor(() => expect(box.querySelector("textarea")?.value).toBe("Yes, at two."));
    expect(draftPress).toHaveBeenCalledTimes(1);
    vi.mocked(workList).mockResolvedValue(paged([row(2, "draft")]));
    press("send");
    // The reply folds into the pill and waits there, with nothing sent, until the wait has run out.
    const undo = () => document.querySelector<HTMLButtonElement>("#bar .undo");
    await vi.waitFor(() => expect(undo()).not.toBeNull());
    expect(document.body.classList.contains("boxed")).toBe(false);
    expect(vi.mocked(draftPress).mock.calls).toEqual([["draft:1", "reply", "Yes,\nat two."]]);
    await vi.waitFor(() => expect(vi.mocked(draftPress).mock.calls).toEqual([["draft:1", "reply", "Yes,\nat two."], ["draft:1", "send", "Yes, at two."]]), { timeout: 4000 });
    expect(undo()).toBeNull();
    // The next reply is taken back within the wait: nothing is sent, and the box has it again as it was.
    (document.getElementById("bar") as HTMLElement).click();
    await vi.waitFor(() => expect(box.querySelector("h1")?.textContent).toBe("Lunch 2?"));
    await new Promise((r) => setTimeout(r, 450));
    press("send");
    await vi.waitFor(() => expect(undo()).not.toBeNull());
    undo()!.click();
    expect(document.body.classList.contains("boxed")).toBe(true);
    expect(box.querySelector("textarea")?.value).toBe("Yes, at one.");
    await new Promise((r) => setTimeout(r, 3200));
    expect(draftPress).toHaveBeenCalledTimes(2);
    // A second Send within the wait lets the first go at once, and only the second can still be taken back.
    vi.mocked(workList).mockResolvedValue(paged([row(2, "draft"), row(3, "draft")]));
    press("send");
    await vi.waitFor(() => expect(undo()).not.toBeNull());
    (document.getElementById("bar") as HTMLElement).click();
    await vi.waitFor(() => expect(box.querySelector("h1, .need")?.textContent).toContain("Lunch 3?"));
    await new Promise((r) => setTimeout(r, 450));
    press("send");
    await vi.waitFor(() => expect(vi.mocked(draftPress).mock.calls.slice(2)).toEqual([["draft:2", "send", "Yes, at one."]]));
    await vi.waitFor(() => expect(undo()).not.toBeNull());
    undo()!.click();
    vi.mocked(workList).mockResolvedValue(null);
    document.body.className = "";
  });

  it("follows a job in an open box that holds nothing to press, and never leaves a line standing that is no longer true", async () => {
    document.body.innerHTML = `<div id="surface"><div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div></div>`;
    localStorage.clear();
    vi.stubGlobal("ResizeObserver", class { observe() {} });
    const { jobAnswer, workList } = await import("./daemon");
    // The list has the running job as a row that needs nothing.
    vi.mocked(workList).mockResolvedValue({ ...paged([]), items: [{ id: "job:j1", state: "in_progress", source: "job", title: "Export the prices" }] });
    const { wireWindow } = await import("./main");
    const { shell } = fakeShell();
    let emit: (ev: DaemonEvent) => void = () => {};
    wireWindow({ ...shell, onDaemonEvent: (run) => (emit = run), bar: { monitor: async () => null, clickable: async () => true } });
    await new Promise((r) => setTimeout(r, 0));
    const box = document.getElementById("box") as HTMLElement;
    const code = (state: string) => emit({ id: "", type: "code", detail: JSON.stringify({ id: "j1", state, goal: "Export the prices" }) } as DaemonEvent);
    const work = () => emit({ id: "work", type: "work", detail: JSON.stringify({ needs_you: 1, ask: null }) } as DaemonEvent);
    code("running");
    document.getElementById("bar")!.click();
    document.getElementById("surface")!.dispatchEvent(new Event("pointerenter"));
    // The running job stands in the box by its name, with its own Stop.
    await vi.waitFor(() => expect([box.querySelector(".job p")?.textContent, box.querySelector(".job button")?.textContent]).toEqual(["Export the prices", "Stop"]));
    // The job asks while the pointer rests on the box: nothing was in front, so the question shows at once.
    const asks = { id: "job:j1", title: "Export the prices", question: "Tabs or commas?", state: "needs_you", source: "job", asks: true };
    vi.mocked(workList).mockResolvedValue(paged([asks]));
    code("stuck");
    work();
    await vi.waitFor(() => expect(box.querySelector("h1")?.textContent).toBe("Tabs or commas?"));
    expect(box.querySelector(".job")).toBeNull();
    // With that question in front another one comes up: the box keeps the first and says in one line that something else waits.
    const other = { id: "job:j2", title: "Parser", question: "Merge it?", state: "needs_you", source: "job", asks: true };
    vi.mocked(workList).mockResolvedValue(paged([other, asks]));
    work();
    await vi.waitFor(() => expect(box.querySelector(":scope > p.quiet")?.textContent).toBe("Something else waits."));
    expect(box.querySelector("h1")?.textContent).toBe("Tabs or commas?");
    // The same job asks something else: that shows at once under the pointer, with the words typed so far, since the old question is not asked any more.
    const field = box.querySelector("input")!;
    field.value = "tab";
    field.dispatchEvent(new Event("input", { bubbles: true }));
    vi.mocked(workList).mockResolvedValue(paged([other, { ...asks, question: "With a header line?" }]));
    work();
    await new Promise((r) => setTimeout(r, 20));
    expect(box.querySelector("h1")?.textContent).toBe("Tabs or commas?");
    vi.mocked(workList).mockResolvedValue(paged([{ ...asks, question: "With a header line?" }, other]));
    work();
    await vi.waitFor(() => expect(box.querySelector("h1")?.textContent).toBe("With a header line?"));
    expect(box.querySelector("input")!.value).toBe("tab");
    // An answer to the old question is not sent as one to the new.
    vi.mocked(jobAnswer).mockClear().mockResolvedValue(false);
    box.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    await vi.waitFor(() => expect(box.textContent).toContain("It is not asking that any more, so nothing was sent."));
    expect(vi.mocked(jobAnswer).mock.calls).toEqual([["j1", "tab", "Tabs or commas?"]]);
    // The next answer goes through, and the refusal goes with it.
    vi.mocked(jobAnswer).mockResolvedValue(true);
    box.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    await vi.waitFor(() => expect(box.textContent).toContain("Sent to Export the prices: tab"));
    expect(box.textContent).not.toContain("nothing was sent");
    box.querySelector("input")!.value = "";
    await vi.waitFor(() => expect(box.querySelector("h1")?.textContent).toBe("Merge it?"));
    vi.mocked(workList).mockResolvedValue(paged([{ ...asks, question: "With a header line?" }, other]));
    // It stays there with the pointer gone too, and the line is the way to the other one.
    document.getElementById("surface")!.dispatchEvent(new Event("pointerenter"));
    work();
    await new Promise((r) => setTimeout(r, 20));
    expect(box.querySelector("h1")?.textContent).toBe("Merge it?");
    box.querySelector<HTMLButtonElement>("[data-else]")!.click();
    expect(box.querySelector("h1")?.textContent).toBe("With a header line?");
    vi.mocked(workList).mockResolvedValue(null);
    vi.unstubAllGlobals();
  });

  it("keeps a finished job in front while another runs, asks and ends under it, and never shows that one as running after", async () => {
    document.body.innerHTML = `<div id="surface"><div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div></div>`;
    localStorage.clear();
    vi.stubGlobal("ResizeObserver", class { observe() {} });
    const { jobStop, workList } = await import("./daemon");
    const ready = { label: "Finished", text: "All tidy.", note: "It left its work on the branch june/code-1.", at: "2026-01-01T10:00:00Z" };
    const told = (needs: string[], ...items: { id: string; state: string; source: string; title: string }[]) => vi.mocked(workList).mockResolvedValue({ ...paged([]), items, page: { needs, parts: [{ item: "job:f", text: "Tidy the list", ready }, ...items.map((i) => ({ item: i.id, text: i.title }))] } } as never);
    const row = (state: string) => ({ id: "job:r", state, source: "job", title: "Export the prices" });
    told([], row("in_progress"));
    const { wireWindow } = await import("./main");
    const { shell } = fakeShell();
    let emit: (ev: DaemonEvent) => void = () => {};
    wireWindow({ ...shell, onDaemonEvent: (run) => (emit = run), bar: { monitor: async () => null, clickable: async () => true } });
    await new Promise((r) => setTimeout(r, 0));
    const box = document.getElementById("box") as HTMLElement;
    const moves = (state: string) => {
      emit({ id: "", type: "code", detail: JSON.stringify({ id: "r", state, goal: "Export the prices\nAn earlier attempt stopped." }) } as DaemonEvent);
      emit({ id: "work", type: "work", detail: JSON.stringify({ needs_you: 1, ask: null }) } as DaemonEvent);
    };
    moves("running");
    document.getElementById("bar")!.click();
    document.getElementById("surface")!.dispatchEvent(new Event("pointerenter"));
    // The running job is named by the first line of its goal, under what is in front and its buttons.
    await vi.waitFor(() => expect([box.querySelector("h1")?.textContent, box.querySelector(".need + .job p")?.textContent]).toEqual(["Tidy the list", "Export the prices"]));
    // The first list after opening has been read, and from here the box keeps what it shows.
    await new Promise((r) => setTimeout(r, 450));
    // A new line of what the job does shows under it, and its Stop still takes a press at once.
    vi.mocked(jobStop).mockClear();
    emit({ id: "", type: "code", detail: JSON.stringify({ id: "r", state: "running", goal: "Export the prices", last: "Running the tests" }) } as DaemonEvent);
    expect(box.querySelector(".job small")?.textContent).toBe("Running the tests");
    box.querySelector<HTMLButtonElement>(".job button")!.click();
    expect(vi.mocked(jobStop).mock.calls).toEqual([["r"]]);
    told(["job:r"], row("needs_you"));
    moves("stuck");
    await vi.waitFor(() => expect(box.querySelector("[data-else]")?.textContent).toBe("Something else waits."));
    expect([box.querySelector("h1")?.textContent, box.querySelector(".job")]).toEqual(["Tidy the list", null]);
    // Once it is dealt with elsewhere, nothing else waits, and the line goes.
    told([]);
    moves("done");
    await vi.waitFor(() => expect(box.querySelector("[data-else]")).toBeNull());
    expect([box.querySelector("h1")?.textContent, box.querySelector(".job")]).toEqual(["Tidy the list", null]);
    expect(document.querySelector("#bar .words")?.textContent).toBe("Finished: Export the prices");
    vi.mocked(workList).mockResolvedValue(null);
    vi.unstubAllGlobals();
  });

  it("never lets a press on one job's Stop land on another that moved under the pointer", async () => {
    document.body.innerHTML = `<div id="surface"><div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div></div>`;
    localStorage.clear();
    vi.stubGlobal("ResizeObserver", class { observe() {} });
    const { jobStop, workList } = await import("./daemon");
    vi.mocked(jobStop).mockClear();
    const running = (...ids: string[]) => vi.mocked(workList).mockResolvedValue({ ...paged([]), items: ids.map((id) => ({ id: `job:${id}`, state: "in_progress", source: "job", title: `Job ${id}` })) });
    running("a", "b");
    const { wireWindow } = await import("./main");
    const { shell } = fakeShell();
    let emit: (ev: DaemonEvent) => void = () => {};
    wireWindow({ ...shell, onDaemonEvent: (run) => (emit = run), bar: { monitor: async () => null, clickable: async () => true } });
    await new Promise((r) => setTimeout(r, 0));
    const box = document.getElementById("box") as HTMLElement;
    const code = (id: string, state: string) => emit({ id: "", type: "code", detail: JSON.stringify({ id, state, goal: `Job ${id}` }) } as DaemonEvent);
    const names = () => [...box.querySelectorAll(".job p")].map((p) => p.textContent);
    code("a", "running");
    code("b", "running");
    document.getElementById("bar")!.click();
    document.getElementById("surface")!.dispatchEvent(new Event("pointerenter"));
    await vi.waitFor(() => expect(names()).toEqual(["Job a", "Job b"]));
    // While the button is down nothing moves, and the list is brought up to date once it is up.
    window.dispatchEvent(new MouseEvent("pointerdown", { button: 0 }));
    running("b");
    code("a", "done");
    expect(names()).toEqual(["Job a", "Job b"]);
    window.dispatchEvent(new MouseEvent("pointerup", { button: 0 }));
    await vi.waitFor(() => expect(names()).toEqual(["Job b"]));
    // A click meant for the first job is not taken by the one that has just come to its place, and a later one is.
    box.querySelector<HTMLButtonElement>(".job button")!.click();
    expect(jobStop).not.toHaveBeenCalled();
    await new Promise((r) => setTimeout(r, 450));
    box.querySelector<HTMLButtonElement>(".job button")!.click();
    expect(vi.mocked(jobStop).mock.calls).toEqual([["b"]]);
    vi.mocked(workList).mockResolvedValue(null);
    vi.unstubAllGlobals();
  });

  it("keeps what it shows while the owner is at it, and takes the keys typed into its fields", async () => {
    document.body.innerHTML = `<div id="surface"><div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div></div>`;
    localStorage.clear();
    vi.stubGlobal("ResizeObserver", class { observe() {} });
    const { workList, draftPress, startDictation } = await import("./daemon");
    vi.mocked(draftPress).mockClear();
    const row = (n: number, asks = false) => ({ id: `draft:${n}`, state: "needs_you", source: "draft", title: "Asha", question: `Lunch ${n}?`, draft: "Yes.", asks });
    const list = (...items: ReturnType<typeof row>[]) => vi.mocked(workList).mockResolvedValue(paged(items));
    list(row(1));
    const { wireWindow } = await import("./main");
    const { shell } = fakeShell();
    let emit: (ev: DaemonEvent) => void = () => {};
    wireWindow({ ...shell, onDaemonEvent: (run) => (emit = run), bar: { monitor: async () => null, clickable: async () => true } });
    const surface = document.getElementById("surface") as HTMLElement;
    const box = document.getElementById("box") as HTMLElement;
    const says = () => box.querySelector("h1")?.textContent;
    const news = async () => {
      emit({ id: "work", type: "work", detail: JSON.stringify({ needs_you: 1, ask: null }) } as DaemonEvent);
      await new Promise((r) => setTimeout(r, 0));
    };
    const notice = (title: string, expires?: string) => emit({ id: "notice", type: "notice", notice: { expires, title, body: "", place: "", id: "", kind: "brief", action: "", until: "" } } as unknown as DaemonEvent);
    await new Promise((r) => setTimeout(r, 0));
    surface.dispatchEvent(new Event("pointerenter"));
    document.getElementById("bar")!.click();
    await vi.waitFor(() => expect(says()).toBe("Lunch 1?"));
    await new Promise((r) => setTimeout(r, 0));

    // Work, a question June can be answered on and a notice all wait for the pointer.
    list(row(2, true), row(1));
    await news();
    notice("Brief");
    expect(says()).toBe("Lunch 1?");
    // A space in a reply being drafted is typed.
    for (const field of box.querySelectorAll("textarea")) {
      const space = new KeyboardEvent("keydown", { code: "Space", key: " ", bubbles: true, cancelable: true });
      field.dispatchEvent(space);
      expect(space.defaultPrevented).toBe(false);
    }
    expect(startDictation).not.toHaveBeenCalled();

    // Putting it off is the owner's own press, so the box goes on, and nothing is deleted.
    box.querySelector<HTMLButtonElement>('button[data-act=""]')!.click();
    expect(says()).toBe("Lunch 2?");
    expect(draftPress).not.toHaveBeenCalled();
    notice("Second");
    expect(says()).toBe("Lunch 2?");
    // A question with an answer window cannot wait.
    notice("Record it?", new Date(Date.now() + 60_000).toISOString());
    expect(says()).toBe("Record it?");
    surface.dispatchEvent(new Event("pointerleave"));
    expect(says()).toBe("Record it?");
    notice("Record this one too?", new Date(Date.now() + 60_000).toISOString());
    expect(says()).toBe("Record it?");
    // What waited comes once the one before is gone, a question in time first and the rest in order.
    for (const next of ["Record this one too?", "Brief", "Second"]) {
      await new Promise((r) => setTimeout(r, 450));
      box.querySelector<HTMLButtonElement>('button[data-act="dismiss"]')!.click();
      await vi.waitFor(() => expect(says()).toBe(next));
    }

    // Closing it in the app closes it here too.
    localStorage.clear();
    const { closeNotice } = await import("./shared/notice");
    closeNotice({ kind: "brief", id: "", title: "Second" });
    window.dispatchEvent(new StorageEvent("storage", { key: localStorage.key(0), newValue: localStorage.getItem(localStorage.key(0)!) }));
    expect(says()).toBe("Lunch 2?");

    // Half typed words keep it too, until they are gone.
    const reply = box.querySelector("textarea")!;
    const type = (text: string) => {
      reply.value = text;
      reply.dispatchEvent(new Event("input", { bubbles: true }));
    };
    type("No.");
    list(row(3));
    await news();
    expect(says()).toBe("Lunch 2?");
    type("Yes.");
    expect(says()).toBe("Lunch 3?");
    vi.mocked(workList).mockResolvedValue(null);
    vi.unstubAllGlobals();
    document.body.className = "";
  });

  it("answers in the box, keeps it while June is thinking, and shows the answer again after it was closed", async () => {
    document.body.innerHTML = `<div id="surface"><div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div></div>`;
    vi.stubGlobal("ResizeObserver", class { observe() {} });
    const { wireWindow } = await import("./main");
    const { shell, pressHotkey } = fakeShell();
    let emit: (ev: DaemonEvent) => void = () => {};
    wireWindow({ ...shell, onDaemonEvent: (run) => (emit = run), bar: { monitor: async () => null, clickable: async () => true } });
    await new Promise((r) => setTimeout(r, 0));
    const surface = document.getElementById("surface") as HTMLElement;
    const box = document.getElementById("box") as HTMLElement;
    const isOpen = () => document.body.classList.contains("boxed");
    pressHotkey();
    await vi.waitFor(() => expect(isOpen()).toBe(true));
    box.querySelector("input")!.value = "what is on my screen";
    box.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    expect(box.querySelector("h2")?.textContent).toBe("what is on my screen");

    // The pointer leaving does not close a question June is still working on.
    surface.dispatchEvent(new Event("pointerenter"));
    surface.dispatchEvent(new Event("pointerleave"));
    await new Promise((r) => setTimeout(r, 400));
    expect(isOpen()).toBe(true);

    // A step that failed on the way leaves no mark, and the answer is there after closing and opening.
    pressHotkey();
    await vi.waitFor(() => expect(isOpen()).toBe(false));
    emit({ id: "", type: "tool", name: "look", detail: "could not look", failed: true } as unknown as DaemonEvent);
    emit({ id: "", type: "answer", text: "A spreadsheet." } as unknown as DaemonEvent);
    emit({ id: "", type: "done" } as unknown as DaemonEvent);
    // The pill says an answer is waiting until the box is opened.
    expect(document.getElementById("bar")!.dataset.state).toBe("answer");
    pressHotkey();
    await vi.waitFor(() => expect(box.querySelector(".ans")?.textContent).toContain("A spreadsheet."));
    expect(box.textContent).not.toContain("could not look");
    pressHotkey();
    await vi.waitFor(() => expect(isOpen()).toBe(false));
    expect(document.getElementById("bar")!.dataset.state).toBe("rest");
    vi.unstubAllGlobals();
    document.body.className = "";
  });

  /** Wires the page with a box that passes clicks, and returns what a test presses and reads. */
  async function boxPage() {
    document.body.innerHTML = `<div id="surface"><div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div></div>`;
    document.body.className = "";
    vi.stubGlobal("ResizeObserver", class { observe() {} });
    const main = await import("./main");
    const { shell, pressHotkey } = fakeShell();
    let emit: (ev: DaemonEvent) => void = () => {};
    main.wireWindow({ ...shell, onDaemonEvent: (run) => (emit = run), bar: { monitor: async () => null, clickable: async () => true } });
    await new Promise((r) => setTimeout(r, 0));
    const box = document.getElementById("box") as HTMLElement;
    const isOpen = () => document.body.classList.contains("boxed");
    const send = (ev: Partial<DaemonEvent>) => emit({ id: "", ...ev } as DaemonEvent);
    const ask = async (text: string) => {
      box.querySelector("input")!.value = text;
      box.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      await new Promise((r) => setTimeout(r, 0));
    };
    pressHotkey();
    await vi.waitFor(() => expect(isOpen()).toBe(true));
    return { box, isOpen, send, ask, pressHotkey, dispatch: main.dispatch };
  }

  it("sends typed words from the end of the field, keeps the keyboard after voice, and hands it to the main window", async () => {
    const { ask: daemonAsk } = await import("./daemon");
    const { box, isOpen, dispatch } = await boxPage();
    const more = () => box.querySelector<HTMLButtonElement>("form .more")!;
    const field = () => box.querySelector("input")!;
    expect(more().getAttribute("aria-label")).toBe("See everything");
    // With words in the field the same place sends them.
    field().value = "what is the tide table?";
    field().dispatchEvent(new Event("input", { bubbles: true }));
    expect(more().getAttribute("aria-label")).toBe("Send");
    vi.mocked(daemonAsk).mockClear();
    more().click();
    await vi.waitFor(() => expect(box.querySelector("h2")?.textContent).toBe("what is the tide table?"));
    expect(isOpen()).toBe(true);
    // Half a question is typed when a voice session folds the box into the pill; when it ends the box is back with the words and the keyboard.
    box.querySelector<HTMLButtonElement>("[data-back]")!.click();
    field().value = "and the date";
    field().focus();
    dispatch({ kind: "voiceOn", id: "v1" });
    expect(isOpen()).toBe(false);
    dispatch({ kind: "voiceOff" });
    await vi.waitFor(() => expect([isOpen(), document.activeElement === field(), field().value]).toEqual([true, true, "and the date"]));
    field().value = "";
    // Without words the place opens the whole list, and the keyboard is not given back to the window behind.
    more().click();
    expect(isOpen()).toBe(false);
    vi.unstubAllGlobals();
  });

  it("sends each question with the screen as it is then, not as it was when the box opened", async () => {
    const daemon = await import("./daemon");
    const { send, ask } = await boxPage();
    vi.mocked(daemon.ask).mockClear();
    vi.mocked(daemon.ask).mockResolvedValue({ id: "q", conversationId: "1" });
    const sent = async (text: string, now: Awaited<ReturnType<typeof daemon.context>>) => {
      vi.mocked(daemon.context).mockResolvedValue(now);
      const before = vi.mocked(daemon.ask).mock.calls.length;
      await ask(text);
      await vi.waitFor(() => expect(daemon.ask).toHaveBeenCalledTimes(before + 1));
      send({ id: "q", type: "answer", text: "Yes." });
      send({ id: "q", type: "done" });
      return vi.mocked(daemon.ask).mock.calls[before][1];
    };
    expect(await sent("what is this", { app: "Reader", title: "Rye two", text: "Mix the flour" })).toBe("Reader · Rye two\nMix the flour");
    expect(await sent("and this", { app: "Editor", title: "list.txt", text: "" })).toBe("Editor · list.txt");
    expect(await sent("yes do that", null)).toBe("");
    vi.unstubAllGlobals();
  });

  it("sends what the box said with the first message, and nothing of it with a follow-up", async () => {
    const daemon = await import("./daemon");
    vi.mocked(daemon.context).mockResolvedValue(null);
    vi.mocked(daemon.ask).mockClear();
    vi.mocked(daemon.ask).mockResolvedValue({ id: "s1", conversationId: "" });
    const { box, send, ask } = await boxPage();
    const lead = box.querySelector("h1")!.textContent!;
    await ask("what do you mean?");
    await vi.waitFor(() => expect(daemon.ask).toHaveBeenCalled());
    expect(vi.mocked(daemon.ask).mock.calls[0][3]).toContain(lead);
    send({ id: "s1", type: "answer", text: "This." });
    send({ id: "s1", type: "done" });
    await ask("ok");
    await vi.waitFor(() => expect(daemon.ask).toHaveBeenCalledTimes(2));
    expect(vi.mocked(daemon.ask).mock.calls[1][3]).toBe("");
    vi.unstubAllGlobals();
  });

  it("ends a conversation whose answer was on screen when the box closes", async () => {
    const { box, isOpen, send, ask, pressHotkey } = await boxPage();
    await ask("what is on my screen");
    send({ type: "answer", text: "A spreadsheet." });
    send({ type: "done" });
    expect(box.querySelector(".ans")?.textContent).toContain("A spreadsheet.");
    pressHotkey();
    await vi.waitFor(() => expect(isOpen()).toBe(false));
    pressHotkey();
    await vi.waitFor(() => expect(isOpen()).toBe(true));
    expect(box.querySelector("h2")).toBeNull();
    vi.unstubAllGlobals();
  });

  it("gives a question only the events of its own ask, also those that come before the ask is confirmed", async () => {
    const daemon = await import("./daemon");
    vi.mocked(daemon.context).mockResolvedValue(null);
    vi.mocked(daemon.ask).mockResolvedValueOnce({ id: "a1", conversationId: "" });
    const { box, send, ask } = await boxPage();
    await ask("what is on my screen");
    send({ id: "a1", type: "error", text: "no model" });
    await vi.waitFor(() => expect(box.textContent).toContain("June could not answer that."));

    let confirm: (r: { id: string; conversationId: string }) => void = () => {};
    vi.mocked(daemon.ask).mockReturnValueOnce(new Promise((r) => (confirm = r)));
    box.querySelector<HTMLButtonElement>("[data-retry]")!.click();
    await new Promise((r) => setTimeout(r, 0));
    send({ id: "a1", type: "error", text: "late news of the first" });
    send({ id: "a2", type: "answer", text: "A spreadsheet." });
    send({ id: "a2", type: "done" });
    confirm({ id: "a2", conversationId: "" });
    await vi.waitFor(() => expect(box.querySelector(".ans")?.textContent).toContain("A spreadsheet."));
    expect(box.textContent).not.toContain("June could not answer that.");
    vi.unstubAllGlobals();
  });

  it("shows a step at work at the press, and what came of it, with the pointer still on the box", async () => {
    document.body.innerHTML = `<div id="surface"><div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div></div>`;
    vi.stubGlobal("ResizeObserver", class { observe() {} });
    vi.stubGlobal("fetch", vi.fn(async () => new Response(null, { status: 202 })));
    const { workList } = await import("./daemon");
    const list = (over: object) => ({ headline: { ask: null }, items: [], page: { lead: "", needs: [], parts: [{ item: "owed:1", tier: "next", text: "Outline", replies: [], offer: null, ...over }] } });
    vi.mocked(workList).mockResolvedValue(list({ offer: { kind: "ask", label: "Outline the report", goal: "g", dir: "" } }));
    const { wireWindow } = await import("./main");
    const { shell } = fakeShell();
    let emit: (ev: DaemonEvent) => void = () => {};
    wireWindow({ ...shell, onDaemonEvent: (run) => (emit = run), bar: { monitor: async () => null, clickable: async () => true } });
    const box = document.getElementById("box")!;
    const work = () => emit({ id: "work", type: "work", detail: JSON.stringify({ needs_you: 0, ask: null }) } as DaemonEvent);
    work();
    document.getElementById("bar")!.click();
    await vi.waitFor(() => expect(box.querySelector("[data-step=go]")).not.toBeNull());
    document.getElementById("surface")!.dispatchEvent(new Event("pointerenter"));
    vi.mocked(workList).mockResolvedValue(list({ step_state: "running" }));
    box.querySelector<HTMLButtonElement>("[data-step=go]")!.click();
    expect(box.querySelector("[data-step=go]")).toBeNull();
    expect(box.textContent).toContain("Outline the report");
    await new Promise((r) => setTimeout(r, 20));
    vi.mocked(workList).mockResolvedValue(list({ ready: { label: "Outline the report", text: "One. Two.", note: "", at: "" } }));
    work();
    await vi.waitFor(() => expect(box.querySelector(".made")?.textContent).toBe("One. Two."));
    vi.mocked(workList).mockResolvedValue(null);
    box.querySelector("input")!.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    vi.unstubAllGlobals();
  });

  it("holds an approval on the pill like a reply, and sends nothing when it is taken back", { timeout: 15000 }, async () => {
    document.body.innerHTML = `<div id="surface"><div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div></div>`;
    vi.stubGlobal("ResizeObserver", class { observe() {} });
    const fetched = vi.fn(async (_url: unknown, _init?: RequestInit) => new Response(null, { status: 204 }));
    vi.stubGlobal("fetch", fetched);
    const { workList } = await import("./daemon");
    const review = { id: 1, number: 7, url: "https://example.test/pull/7", verdict: { verdict: "ready", why: "it is small" } };
    vi.mocked(workList).mockResolvedValue(paged([{ id: "review:1", title: "Retry", question: "x/y #7: it is small", state: "needs_you", source: "review", review }]));
    const { wireWindow } = await import("./main");
    const { shell } = fakeShell();
    let emit: (ev: DaemonEvent) => void = () => {};
    wireWindow({ ...shell, onDaemonEvent: (run) => (emit = run), bar: { monitor: async () => null, clickable: async () => true } });
    emit({ id: "work", type: "work", detail: JSON.stringify({ needs_you: 1, ask: null }) } as DaemonEvent);
    document.getElementById("bar")!.click();
    const approve = () => document.querySelector<HTMLButtonElement>('#box button[data-act="approve"]');
    await vi.waitFor(() => expect(approve()?.textContent).toBe("Approve #7"));
    approve()!.click();
    const undo = await vi.waitFor(() => {
      const b = document.querySelector<HTMLButtonElement>("#bar .undo");
      expect(b).toBeTruthy();
      return b!;
    });
    undo.click();
    await new Promise((r) => setTimeout(r, 3300));
    expect(fetched.mock.calls.some(([url]) => String(url).includes("/approve"))).toBe(false);
    // Left alone, it goes out once the wait is over.
    await vi.waitFor(() => expect(approve()).toBeTruthy());
    await new Promise((r) => setTimeout(r, 450));
    approve()!.click();
    await vi.waitFor(() => expect(fetched.mock.calls.some(([url, init]) => String(url).endsWith("/reviews/1/approve") && (init as RequestInit | undefined)?.method === "POST")).toBe(true), { timeout: 5000 });
    // The pill says it for a few seconds as it happens, and then no more, so a box opened later does not say it late.
    const says = () => [document.getElementById("bar")!.dataset.state, document.querySelector("#bar .words")?.textContent];
    await vi.waitFor(() => expect(says()).toEqual(["told", "Approved #7"]));
    await vi.waitFor(() => expect(says()[0]).not.toBe("told"), { timeout: 5000 });
    expect(document.getElementById("box")!.textContent).not.toContain("Approved #7");
    vi.mocked(workList).mockResolvedValue(null);
    vi.unstubAllGlobals();
  });

  it("offers the way back after a session was opened, until it is used", async () => {
    document.body.innerHTML = `<div id="surface"><div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div></div>`;
    vi.stubGlobal("ResizeObserver", class { observe() {} });
    vi.stubGlobal("fetch", vi.fn(async () => new Response(null, { status: 204 })));
    const { workList } = await import("./daemon");
    vi.mocked(workList).mockResolvedValue(paged([{ id: "session:a", title: "Tide", question: "Merge it?", state: "needs_you", source: "session", resume: "claude --resume a", dir: "/code/tide" }]));
    const { wireWindow } = await import("./main");
    const { shell } = fakeShell();
    const did: string[] = [];
    let emit: (ev: DaemonEvent) => void = () => {};
    wireWindow({ ...shell, onDaemonEvent: (run) => (emit = run), bar: { monitor: async () => null, clickable: async () => true }, remember: async () => did.push("remember") > 0, back: async () => void did.push("back") });
    emit({ id: "work", type: "work", detail: JSON.stringify({ needs_you: 1, ask: null }) } as DaemonEvent);
    document.getElementById("bar")!.click();
    const open = await vi.waitFor(() => {
      const b = [...document.querySelectorAll<HTMLButtonElement>("#box button")].find((x) => x.textContent === "Open it");
      expect(b).toBeTruthy();
      return b!;
    });
    vi.mocked(workList).mockResolvedValue(null);
    const booked = vi.spyOn(globalThis, "setTimeout");
    open.click();
    const back = await vi.waitFor(() => {
      const b = document.querySelector<HTMLButtonElement>("#bar .back");
      expect(b).toBeTruthy();
      return b!;
    });
    // The way back stays for ten minutes, and something new that needs the owner still shows beside it.
    expect(booked.mock.calls.some(([, ms]) => ms === 10 * 60_000)).toBe(true);
    booked.mockRestore();
    const pill = () => [document.getElementById("bar")!.dataset.state, document.querySelector("#bar .back") !== null];
    vi.mocked(workList).mockResolvedValue(paged([{ id: "job:n", title: "Export", question: "Tabs?", state: "needs_you", source: "job", asks: true }]));
    emit({ id: "work", type: "work", detail: JSON.stringify({ needs_you: 1, ask: { id: "job:n", title: "Export", question: "Tabs?", dir: "" }, ping: false }) } as DaemonEvent);
    await vi.waitFor(() => expect(pill()).toEqual(["ask", true]));
    vi.mocked(workList).mockResolvedValue(paged([]));
    emit({ id: "work", type: "work", detail: JSON.stringify({ needs_you: 0, ask: null }) } as DaemonEvent);
    await vi.waitFor(() => expect(pill()).toEqual(["back", true]));
    vi.mocked(workList).mockResolvedValue(null);
    // The window to go back to is noted before the terminal comes up.
    expect(did).toEqual(["remember"]);
    expect(back).toBeTruthy();
    document.querySelector<HTMLButtonElement>("#bar .back")!.click();
    expect(did).toEqual(["remember", "back"]);
    expect(document.querySelector("#bar .back")).toBeNull();
    document.querySelector("#box input")!.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    vi.unstubAllGlobals();
  });

  it("names on the closed pill what waits now, not what waited before", async () => {
    document.body.innerHTML = `<div id="surface"><div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div></div>`;
    vi.stubGlobal("ResizeObserver", class { observe() {} });
    const { workList } = await import("./daemon");
    const { wireWindow } = await import("./main");
    const { shell } = fakeShell();
    let emit: (ev: DaemonEvent) => void = () => {};
    wireWindow({ ...shell, onDaemonEvent: (run) => (emit = run), bar: { monitor: async () => null, clickable: async () => true } });
    for (const id of ["job:old", "job:new"]) {
      const line = `Ship ${id}?`;
      const ask = { id, title: id, question: line, dir: "" };
      vi.mocked(workList).mockResolvedValue({ ...paged([{ ...ask, state: "needs_you", source: "job", asks: true }]), headline: { ask } });
      emit({ id: "work", type: "work", detail: JSON.stringify({ needs_you: 1, ask, ping: false }) } as DaemonEvent);
      await vi.waitFor(() => expect(document.querySelector("#bar .say")?.textContent).toContain(line));
      // Opened once, so the box has read a list, and closed again.
      document.getElementById("bar")!.click();
      await vi.waitFor(() => expect(document.getElementById("box")?.textContent).toContain(line));
      document.querySelector("#box input")!.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
      expect(document.body.classList.contains("boxed")).toBe(false);
    }
    vi.mocked(workList).mockResolvedValue(null);
    emit({ id: "work", type: "work", detail: JSON.stringify({ needs_you: 0, ask: null, ping: false }) } as DaemonEvent);
    await vi.waitFor(() => expect(document.getElementById("bar")?.dataset.state).toBe("rest"));
    vi.unstubAllGlobals();
  });

  it("keeps a voice session on the pill, where it can be stopped", async () => {
    document.body.innerHTML = `<div id="surface"><div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div></div>`;
    vi.stubGlobal("ResizeObserver", class { observe() {} });
    const { voiceStop } = await import("./daemon");
    vi.mocked(voiceStop).mockClear().mockResolvedValue(undefined);
    const { wireWindow, dispatch } = await import("./main");
    const { shell } = fakeShell();
    wireWindow({ ...shell, bar: { monitor: async () => null, clickable: async () => true } });
    await new Promise((r) => setTimeout(r, 0));
    dispatch({ kind: "voiceOn", id: "v1" });
    expect(document.body.classList.contains("boxed")).toBe(false);
    document.querySelector<HTMLButtonElement>("#bar .stop")!.click();
    await vi.waitFor(() => expect(voiceStop).toHaveBeenCalled());
    expect(document.body.classList.contains("boxed")).toBe(false);
    // Half a question outlives a voice session, and Stop works on a June that is gone.
    dispatch({ kind: "voiceOff" });
    document.getElementById("bar")!.click();
    const field = () => document.querySelector<HTMLInputElement>("#box input");
    field()!.value = "half a question";
    dispatch({ kind: "voiceOn", id: "v2" });
    expect(field()).toBeNull();
    vi.mocked(voiceStop).mockRejectedValue(new Error("no June"));
    document.querySelector<HTMLButtonElement>("#bar .stop")!.click();
    await vi.waitFor(() => expect(field()?.value).toBe("half a question"));
    vi.unstubAllGlobals();
  });

  it("takes the voice view away when the session ends, with the pointer still on the box", async () => {
    const { workList } = await import("./daemon");
    vi.mocked(workList).mockResolvedValue({ headline: { ask: null }, items: [] });
    const { box, dispatch } = await boxPage();
    await new Promise((r) => setTimeout(r, 0));
    document.getElementById("surface")!.dispatchEvent(new Event("pointerenter"));
    dispatch({ kind: "voiceOn", id: "v1" });
    expect(box.querySelector(".voice")).not.toBeNull();
    dispatch({ kind: "voiceOff" });
    expect(box.querySelector(".voice")).toBeNull();
    vi.mocked(workList).mockResolvedValue(null);
    vi.unstubAllGlobals();
  });

  it("answers a question typed while a card is up in the card's place, and the mouse never gives a button the keyboard", async () => {
    const daemon = await import("./daemon");
    vi.mocked(daemon.ask).mockResolvedValue({ id: "q", conversationId: "1" });
    const { box, send, ask, pressHotkey } = await boxPage();
    send({ id: "notice", type: "notice", notice: { title: "Water the plants", body: "", place: "", id: "", kind: "brief" } } as unknown as DaemonEvent);
    await vi.waitFor(() => expect(box.textContent).toContain("Water the plants"));
    const press = new MouseEvent("mousedown", { bubbles: true, cancelable: true });
    box.querySelector("button")!.dispatchEvent(press);
    expect(press.defaultPrevented).toBe(true);
    await ask("rename the banner");
    send({ id: "q", type: "answer", text: "Renamed." });
    send({ id: "q", type: "done" });
    await vi.waitFor(() => expect(box.querySelector(".ans")?.textContent).toContain("Renamed."));
    expect(box.textContent).not.toContain("Water the plants");
    // Done brings the card back.
    [...box.querySelectorAll("button")].find((b) => b.textContent?.startsWith("Done"))!.click();
    await vi.waitFor(() => expect(box.textContent).toContain("Water the plants"));
    pressHotkey();
    vi.unstubAllGlobals();
  });

  it("holds a notice behind a conversation, counts it on Done and shows it when Done is pressed", async () => {
    const { box, send, ask } = await boxPage();
    await ask("what is on my screen");
    send({ type: "answer", text: "A spreadsheet." });
    send({ type: "done" });
    send({ type: "notice", notice: { title: "The brief is ready", body: "", place: "", id: "", kind: "brief" } } as Partial<DaemonEvent>);
    expect(box.querySelector(".ans")?.textContent).toContain("A spreadsheet.");
    const done = box.querySelector<HTMLButtonElement>("[data-back]")!;
    expect(done.textContent).toBe("Done · One needs you");
    // The pressed button goes with the old markup, and the field has the keyboard after it.
    done.focus();
    done.click();
    expect(box.textContent).toContain("The brief is ready");
    expect(document.activeElement).toBe(box.querySelector("input"));
    // The second press of a double click lands on what moved under the pointer, and does nothing.
    box.querySelector(".more")!.dispatchEvent(new MouseEvent("click", { bubbles: true, detail: 2 }));
    expect(document.body.classList.contains("boxed")).toBe(true);
    document.activeElement!.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    expect(document.body.classList.contains("boxed")).toBe(false);
    vi.unstubAllGlobals();
  });

  it("does not let the late reply of an older ask take the place of the newest one", async () => {
    const daemon = await import("./daemon");
    vi.mocked(daemon.context).mockResolvedValue(null);
    let first: (r: { id: string; conversationId: string }) => void = () => {};
    vi.mocked(daemon.ask).mockReturnValueOnce(new Promise((r) => (first = r)));
    vi.mocked(daemon.ask).mockResolvedValueOnce({ id: "b2", conversationId: "" });
    const { box, send, ask } = await boxPage();
    await ask("the first question");
    await ask("the second question");
    first({ id: "b1", conversationId: "" });
    await new Promise((r) => setTimeout(r, 0));
    send({ id: "b2", type: "answer", text: "The second answer." });
    send({ id: "b2", type: "done" });
    expect(box.querySelector(".ans")?.textContent).toContain("The second answer.");
    vi.unstubAllGlobals();
  });

  it("says in the box that voice would not start, and leaves the last answer as it was", async () => {
    const daemon = await import("./daemon");
    vi.mocked(daemon.voiceStart).mockRejectedValue(new Error("Voice needs a Gemini key."));
    const { box, send, ask, isOpen, pressHotkey } = await boxPage();
    await ask("what is on my screen");
    send({ type: "answer", text: "A spreadsheet." });
    send({ type: "done" });
    document.dispatchEvent(new KeyboardEvent("keydown", { code: "Space", key: " ", shiftKey: true, bubbles: true }));
    await vi.waitFor(() => expect(box.textContent).toContain("Voice needs a Gemini key."));
    expect(box.textContent).not.toContain("June could not answer that.");
    pressHotkey();
    await vi.waitFor(() => expect(isOpen()).toBe(false));
    await ask("and now");
    expect(box.textContent).not.toContain("Voice needs a Gemini key.");
    vi.mocked(daemon.voiceStart).mockReset();
    vi.unstubAllGlobals();
  });

  it("keeps the caret, an open fold and the answer's place when the box is drawn again", async () => {
    const { box, send, ask, dispatch } = await boxPage();
    await ask("what is on my screen");
    send({ type: "answer", text: "A spreadsheet.", evidence: [{ title: "Tide tables", meta: "Notes", body: "x" }] } as Partial<DaemonEvent>);
    send({ type: "done" });
    const field = () => box.querySelector("input")!;
    field().focus();
    field().value = "and the next";
    field().setSelectionRange(3, 3);
    box.querySelector("details")!.open = true;
    box.querySelector<HTMLElement>(".ans")!.scrollTop = 40;
    dispatch({ kind: "hint", text: "Listening" });
    expect(field().placeholder).toBe("Listening");
    expect(field().selectionStart).toBe(3);
    expect(box.querySelector("details")!.open).toBe(true);
    expect(box.querySelector<HTMLElement>(".ans")!.scrollTop).toBe(40);
    vi.unstubAllGlobals();
  });

  it("does not fold while a mouse button is held, and folds at the release outside it", async () => {
    document.body.innerHTML = `<div id="surface"><div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div></div>`;
    vi.stubGlobal("ResizeObserver", class { observe() {} });
    const { wireWindow } = await import("./main");
    const { shell } = fakeShell();
    let shellLeft = () => {};
    let emit: (ev: DaemonEvent) => void = () => {};
    wireWindow({ ...shell, onLeft: (run) => (shellLeft = run), onDaemonEvent: (run) => (emit = run), bar: { monitor: async () => null, clickable: async () => true } });
    await new Promise((r) => setTimeout(r, 0));
    const surface = document.getElementById("surface") as HTMLElement;
    const isOpen = () => document.body.classList.contains("boxed");
    vi.useFakeTimers();
    try {
      // The box is open by a pointer that stayed on a question, so only the pointer keeps it.
      emit({ id: "work", type: "work", detail: JSON.stringify({ needs_you: 1, ask: { id: "job:a", title: "Fix login", question: "Ship it?", dir: "" }, ping: false }) } as DaemonEvent);
      await vi.advanceTimersByTimeAsync(0);
      surface.dispatchEvent(new Event("pointerenter"));
      await vi.advanceTimersByTimeAsync(400);
      expect(isOpen()).toBe(true);
      // The owner drags a selection out of the box: the page and the shell both tell of the leaving, and the box stays.
      document.getElementById("box")!.dispatchEvent(new MouseEvent("pointerdown", { bubbles: true }));
      surface.dispatchEvent(new Event("pointerleave"));
      shellLeft();
      await vi.advanceTimersByTimeAsync(2000);
      expect(isOpen()).toBe(true);
      // The button is let go outside the box, and the box folds as after any leaving.
      window.dispatchEvent(new MouseEvent("pointerup", { clientX: 5000, clientY: 5000 }));
      await vi.advanceTimersByTimeAsync(2000);
      expect(isOpen()).toBe(false);
      // Words already selected are not picked up by the system's own drag, so the press goes on and the box stays until the button is let go.
      surface.dispatchEvent(new Event("pointerenter"));
      await vi.advanceTimersByTimeAsync(400);
      document.getElementById("box")!.dispatchEvent(new MouseEvent("pointerdown", { bubbles: true }));
      const drag = new Event("dragstart", { cancelable: true });
      window.dispatchEvent(drag);
      expect(drag.defaultPrevented).toBe(true);
      surface.dispatchEvent(new Event("pointerleave"));
      shellLeft();
      await vi.advanceTimersByTimeAsync(3000);
      expect(isOpen()).toBe(true);
      window.dispatchEvent(new MouseEvent("pointerup", { clientX: 5000, clientY: 5000 }));
      await vi.advanceTimersByTimeAsync(2000);
      expect(isOpen()).toBe(false);
      // A press that ends without its release being told here does not leave the box stuck open, and another button never holds it.
      const ends: [string, () => void][] = [
        ["a menu", () => window.dispatchEvent(new Event("contextmenu"))],
        ["another window", () => window.dispatchEvent(new Event("blur"))],
        ["a move with no button down", () => window.dispatchEvent(new MouseEvent("pointermove", { buttons: 0, clientX: 5000, clientY: 5000 }))],
        ["the right button", () => {}],
      ];
      for (const [how, end] of ends) {
        surface.dispatchEvent(new Event("pointerenter"));
        await vi.advanceTimersByTimeAsync(400);
        expect(isOpen(), how).toBe(true);
        document.getElementById("box")!.dispatchEvent(new MouseEvent("pointerdown", { bubbles: true, button: how === "the right button" ? 2 : 0 }));
        surface.dispatchEvent(new Event("pointerleave"));
        end();
        await vi.advanceTimersByTimeAsync(2000);
        expect(isOpen(), how).toBe(false);
      }
    } finally {
      vi.useRealTimers();
      vi.unstubAllGlobals();
    }
  });

  it("opens on a pointer that stays only when something is on the pill, and closes only when it leaves and nothing is being typed", async () => {
    document.body.innerHTML = `<div id="surface"><div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div></div>`;
    vi.stubGlobal("ResizeObserver", class { observe() {} });
    const { wireWindow } = await import("./main");
    const { shell, calls } = fakeShell();
    let emit: (ev: DaemonEvent) => void = () => {};
    let shellLeft = () => {};
    wireWindow({ ...shell, onLeft: (run) => (shellLeft = run), onDaemonEvent: (run) => (emit = run), bar: { monitor: async () => null, clickable: async () => true } });
    await new Promise((r) => setTimeout(r, 0));
    const surface = document.getElementById("surface") as HTMLElement;
    const isOpen = () => document.body.classList.contains("boxed");
    vi.useFakeTimers();
    try {
      const pointer = async (type: string, ms: number) => {
        surface.dispatchEvent(new Event(type));
        await vi.advanceTimersByTimeAsync(ms);
      };
      // At rest a pointer that stays opens nothing.
      await pointer("pointerenter", 400);
      expect(isOpen()).toBe(false);
      await pointer("pointerleave", 400);
      // With a question on the pill, it opens after a deliberate moment.
      emit({ id: "work", type: "work", detail: JSON.stringify({ needs_you: 1, ask: { id: "job:a", title: "Fix login", question: "Ship it?", dir: "" }, ping: false }) } as DaemonEvent);
      await vi.advanceTimersByTimeAsync(0);
      await pointer("pointerenter", 280);
      expect(isOpen()).toBe(false);
      await vi.advanceTimersByTimeAsync(40);
      expect(isOpen()).toBe(true);
      expect(calls).not.toContain("raise");
      await pointer("pointerleave", 300);
      expect(isOpen()).toBe(true);
      await vi.advanceTimersByTimeAsync(30);
      expect(isOpen()).toBe(false);
      // The page is not told of every leaving, so the shell's word closes the box too.
      await pointer("pointerenter", 320);
      expect(isOpen()).toBe(true);
      shellLeft();
      await vi.advanceTimersByTimeAsync(330);
      expect(isOpen()).toBe(false);
      await pointer("pointerenter", 320);
      // A press keeps the box as tall as the pointer is low, for a moment or until the pointer leaves.
      const box = document.getElementById("box") as HTMLElement;
      const tall = () => box.style.minHeight !== "";
      surface.dispatchEvent(new MouseEvent("pointermove", { clientY: 300 }));
      box.click();
      expect(tall()).toBe(true);
      // The pointer moving up does not change the height that is held.
      const held = box.style.minHeight;
      surface.dispatchEvent(new MouseEvent("pointermove", { clientY: 120 }));
      expect(box.style.minHeight).toBe(held);
      await vi.advanceTimersByTimeAsync(1300);
      expect(tall()).toBe(false);
      box.click();
      surface.dispatchEvent(new Event("pointerleave"));
      expect(tall()).toBe(false);
      surface.dispatchEvent(new Event("pointerenter"));
      document.querySelector("#box input")!.dispatchEvent(new Event("input", { bubbles: true }));
      await pointer("pointerleave", 1000);
      expect(isOpen()).toBe(true);
    } finally {
      vi.useRealTimers();
      vi.unstubAllGlobals();
    }
  });
});

// The context read is what a question about what is on screen is answered from, and it is fired off behind the show rather than before it, so a question sent in the first seconds after the hotkey used to go with nothing.
describe("a question asked while the screen context is still being read", () => {
  beforeEach(async () => {
    vi.resetModules();
    vi.clearAllMocks();
    const { probe, matters } = await import("./daemon");
    vi.mocked(probe).mockResolvedValue(true);
    vi.mocked(matters).mockResolvedValue(null);
    document.body.innerHTML = `<div id="bar"><canvas></canvas><div class="say"></div></div><div id="box"></div>`;
  });

  it("waits for the read and sends the screen text with the question", async () => {
    const { context, ask } = await import("./daemon");
    let land: () => void = () => {};
    vi.mocked(context).mockReturnValue(
      new Promise((resolve) => {
        land = () => resolve({ app: "Brave", title: "Invoice 42", text: "Invoice 42 is due on Friday." });
      }),
    );
    vi.mocked(ask).mockReturnValue(new Promise(() => {}));

    const { dispatch } = await import("./main");
    await new Promise((r) => setTimeout(r, 0));
    dispatch({ kind: "type", value: "when is this due" });
    dispatch({ kind: "enter" });

    // Nothing has gone to the daemon yet: the read the question needs is still out.
    expect(ask).not.toHaveBeenCalled();

    land();
    await new Promise((r) => setTimeout(r, 0));
    expect(vi.mocked(ask).mock.calls[0][1]).toBe("Brave · Invoice 42\nInvoice 42 is due on Friday.");
  });
});
