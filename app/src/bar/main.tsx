/** The hover window's page: makes the store, draws June's bar and joins both to the desktop. */

import { cursorPosition, getCurrentWindow, primaryMonitor } from "@tauri-apps/api/window";
import { invoke } from "@tauri-apps/api/core";
import { listen } from "@tauri-apps/api/event";
import { createRoot } from "react-dom/client";
import { Provider } from "react-redux";

import { setPort } from "../daemon";
import { HIDE_KEY, readHide } from "../shared/hide";
import { onNoticeClosed } from "../shared/notice";
import { pageSeen, SEEN_KEY } from "../shared/seen";
import { applyTheme, readTheme, themeChoice } from "../shared/theme";
import type { DaemonEvent } from "../shared/wire";
import { themeFromStorage } from "../state";
import { Bar } from "./Bar";
import { wireWindow, type Shell } from "./shell";
import { createHover, refresh } from "./events";
import { connect, desk } from "./june";
import { closedElsewhere } from "./notices";
import { h } from "./store";

/** How often a page that hears nothing asks whether June still runs, and how soon it asks again after a miss, in milliseconds. */
const PROBE_MS = 15000;
const PROBE_AGAIN_MS = 1000;

export const store = createHover();
let sized = (): void => {};

/** Draws the bar and gives it the window. Input: the shell, or undefined in a plain browser. Output: what takes the bar off the page again. */
export function start(shell?: Shell): () => void {
  const root = createRoot(document.getElementById("root")!);
  root.render(<Provider store={store}><Bar onSize={onSize} /></Provider>);
  if (shell) sized = wireWindow(store, shell);
  else void store.dispatch(refresh());
  return () => root.unmount();
}
const onSize = () => sized();

// Switches that exist only on the Vite dev server: ?token= stands in for the secret the shell hands over, ?port= points at another daemon, ?theme= holds light or dark, and ?mock=voice plays a talk with nobody at the other end.
const dev = new URLSearchParams(import.meta.env.DEV ? location.search : "");
if (dev.get("port")) setPort(dev.get("port")!);
if (import.meta.env.DEV && dev.get("mock") === "voice") void import("../mock").then(({ playVoice }) => playVoice(store));
desk.token = () => invoke<string>("ipc_token").catch(() => dev.get("token") ?? undefined);
desk.chime = () => void invoke("chime").catch(() => {});

void applyTheme(dev.get("theme") ? themeChoice(dev.get("theme")) : readTheme());
// The main window shares this page's storage: a theme or a time to hide picked there, its page being read and a notice closed there all count here too.
window.addEventListener("storage", (e) => {
  if (e.key === SEEN_KEY) store.dispatch(h.pageShown(pageSeen()));
  if (e.key === HIDE_KEY) store.dispatch(h.hideChosen(readHide()));
  const theme = dev.get("theme") ? undefined : themeFromStorage(e);
  if (theme) void applyTheme(theme);
});
onNoticeClosed((closed) => store.dispatch(closedElsewhere(closed)));

setInterval(() => {
  const up = store.getState().up;
  void store.dispatch(connect()).then(() => {
    const s = store.getState();
    if (s.misses === 1) setTimeout(() => void store.dispatch(connect()), PROBE_AGAIN_MS);
    if (s.up && up === false) void store.dispatch(refresh());
  });
}, PROBE_MS);

const hears = (name: string, run: (payload: string) => void) => void listen<string>(name, (e) => run(e.payload)).catch((e) => console.error(`june: could not listen for ${name}`, e));

/** The shell under Tauri, or undefined in a plain browser, where getCurrentWindow throws. */
function tauri(): Shell | undefined {
  try {
    return {
      win: getCurrentWindow(),
      raise: () => invoke("raise"),
      release: () => invoke("release"),
      remember: () => invoke("remember"),
      back: () => invoke("back"),
      pointer: () => cursorPosition(),
      bar: { monitor: () => primaryMonitor(), clickable: (rect) => invoke<boolean>("input_region", { rect }).catch(() => false) },
      onDaemonEvent: (run) => hears("june://daemon-event", (payload) => run(JSON.parse(payload) as DaemonEvent)),
      onToggle: (run) => hears("june://toggle", run),
      onLeft: (run) => hears("june://left", run),
      watchPresses: (on) => void invoke("watch_presses", { on }).catch(() => {}),
      onPressOutside: (run) => hears("june://pressed-outside", run),
      onConceal: (run) => (hears("june://conceal", () => run(true)), hears("june://reveal", () => run(false))),
    };
  } catch {
    return undefined;
  }
}
if (import.meta.env.MODE !== "test") start(tauri());
