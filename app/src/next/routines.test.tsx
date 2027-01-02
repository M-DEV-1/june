// @vitest-environment jsdom
import { cleanup } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import { juneApi } from "./api";
import { renderApp } from "./testing";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("a yes to a habit makes a routine and removing a routine turns its habit off, so each reads both lists again", async () => {
  const { store, calls } = renderApp({ habits: [] }, { place: "work" });
  await Promise.all([store.dispatch(juneApi.endpoints.habits.initiate()), store.dispatch(juneApi.endpoints.routines.initiate())]);
  const { changeHabit, createRoutine, deleteRoutine } = juneApi.endpoints;
  for (const change of [changeHabit.initiate({ id: 1, change: "yes" }), createRoutine.initiate({ text: "Tidy", schedule: "daily" }), deleteRoutine.initiate("1")]) {
    calls.length = 0;
    await store.dispatch(change as ReturnType<typeof deleteRoutine.initiate>);
    await vi.waitFor(() => expect(calls.filter((c) => c.method === "GET").map((c) => c.path).sort()).toEqual(expect.arrayContaining(["/habits", "/routines"])));
  }
});
