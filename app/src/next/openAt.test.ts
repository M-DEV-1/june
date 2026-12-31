/** Tests for where a clicked notice, the bar and old names of pages land. */

import { describe, expect, it } from "vitest";

import { openTarget, parseOpenAt, parseTarget } from "./openAt";
import { SETTINGS_PAGES, makeStore, ui } from "./store";

describe("parseOpenAt", () => {
  it("rejects nothing stored, malformed JSON, and a place this window has no screen for", () => {
    expect(parseOpenAt(null)).toBeUndefined();
    expect(parseOpenAt("not json")).toBeUndefined();
    expect(parseOpenAt(JSON.stringify({ place: "nowhere", id: "1" }))).toBeUndefined();
    expect(parseOpenAt(JSON.stringify({ id: "1" }))).toBeUndefined();
  });
});

describe("every place a notice can name", () => {
  it.each([
    ["work", { place: "work", workAll: false, workId: "7" }],
    ["tasks", { place: "work", workAll: true, taskId: "7" }],
    ["chats", { place: "history", history: "chats", conversationId: "7" }],
    ["meetings", { place: "history", history: "meetings", meetingId: "7" }],
    ["days", { place: "history", history: "days", date: "7" }],
    ["routine", { place: "settings", settingsPage: "own", routineId: "7" }],
    ["routines", { place: "settings", settingsPage: "own", routineId: "7" }],
    ["settings", { place: "settings", settingsPage: "" }],
  ])("%s opens the page that holds it now, with its row", (place, there) => {
    const store = makeStore();
    // A filter for another kind must not hide what is opened.
    store.dispatch(ui.historyNarrowed(place === "days" ? "chats" : "days"));
    openTarget(store.dispatch, parseTarget({ place, id: "7" })!);
    expect(store.getState().ui).toMatchObject(there);
    if (there.place === "history") expect(store.getState().ui.historyOnly).toBeUndefined();
  });
});

describe("a notice about Settings", () => {
  it.each([...SETTINGS_PAGES.map((p) => ({ id: p as string | undefined, page: p as string })), { id: undefined, page: "" }, { id: "features", page: "" }])("with the id $id opens the page $page", ({ id, page }) => {
    const store = makeStore();
    openTarget(store.dispatch, parseTarget({ place: "settings", id })!);
    expect(store.getState().ui).toMatchObject({ place: "settings", settingsPage: page });
  });
});
