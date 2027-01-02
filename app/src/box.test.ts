import { describe, expect, it } from "vitest";
import { askedParts, boxModel, boxSaid, boxShowsToRead, boxText, shownQuestion, whereOf } from "./box";

const need = { id: "job:k4", title: "Tidy the invoice export", line: "Drop the invoice export's old column", about: "The old column in ledger's invoice export is no longer read. A yes removes it.", question: "Shall I drop the old column?", dir: "/w/ledger", asks: true };
const page = { lead: "The invoice export waits on one choice.", bar: "", parts: [{ item: "job:k4", tier: "now", text: "", replies: ["Drop it", "Keep it"], offer: null }] };

describe("what the box says, as sent with the owner's words", () => {
  it("holds every line and choice the box shows, and the item they belong to", () => {
    const box = boxModel({ needs: [need], page });
    const said = boxText(box);
    for (const line of [box.lead, box.question!.text, box.question!.where, need.id, ...box.question!.replies.map((r) => r.label)]) expect(said).toContain(line);
  });
});

describe("what the chat shows of what the box said", () => {
  it("is the question alone, without the item, the choices or the draft", () => {
    const said = boxText(boxModel({ needs: [need], page }));
    expect(said).toContain("Item: job:k4");
    expect(shownQuestion(said)).toBe(need.line);
    expect(shownQuestion("Nothing needs you.")).toBe("");
  });
});

describe("what stands in the box's head and what can be copied", () => {
  it("names a step's item, never that nothing needs the owner", () => {
    const parts = [{ item: "task:3", tier: "later", text: "Retry the price list", replies: null, offer: { kind: "ask", label: "Retry it", goal: "g", dir: "" } }];
    const box = boxModel({ needs: [], page: { lead: "", parts } });
    expect([box.lead, box.step?.item]).toEqual(["Retry the price list", "task:3"]);
  });

  it("shows a review's note though the daemon gives the item an empty draft", () => {
    const review = { id: 1, number: 53, url: "u", verdict: { verdict: "not_ready", why: "it drops a row", note: "Please keep the last row." } };
    const needs = [{ id: "review:1", source: "review", review, draft: "", line: "Nightly export", about: "", title: "", question: "", dir: "", asks: false }];
    const box = boxModel({ needs, page: { lead: "", parts: [{ item: "review:1", tier: "now", text: "Nightly export" }] } });
    expect(box.question?.draft).toBe("Please keep the last row.");
  });
});

describe("a question as the box shows it", () => {
  it("is whole when it is short, keeps its last sentences when it is long, and names its project and pull request", () => {
    const short = "Do you want me to merge #412 now?";
    expect(askedParts(short)).toEqual([short, ""]);
    // What is about to be allowed shows whole, also when the subject says it.
    const command = `It wants to run this, and needs your yes:\n${"x".repeat(300)} end`;
    expect(askedParts(command, command, true)).toEqual([command, ""]);
    const sentences = Array.from({ length: 9 }, (_, i) => `Sentence ${i} names table ${i * 7} and asks nothing.`);
    const [shown, rest] = askedParts(`${sentences.join(" ")} Shall I?`);
    // The question itself is at the end, so the end shows whole from a sentence's start, and what led up to it is folded.
    expect(shown.length).toBeLessThanOrEqual(240);
    expect([shown.startsWith("Sentence"), shown.endsWith("Shall I?")]).toEqual([true, true]);
    // One without a space or a full stop is cut by its length alone.
    expect(askedParts("問".repeat(300))).toEqual(["問".repeat(240), "問".repeat(60)]);
    expect(`${rest} ${shown}`).toBe(`${sentences.join(" ")} Shall I?`);
    expect([whereOf("/code/harbor", "https://github.com/x/harbor/pull/1731"), whereOf("/code/harbor"), whereOf()]).toEqual(["harbor · pull request 1731", "harbor", ""]);
  });

  it("has the subject, what it is about and the question itself, with no line over a single one", () => {
    const { lead, question } = boxModel({ needs: [need], page });
    expect([lead, question!.text, question!.about, question!.asked, question!.where]).toEqual(["", need.line, need.about, need.question, "ledger"]);
    // What is asked is not said twice.
    expect(boxModel({ needs: [{ ...need, question: need.line }], page }).question!.asked).toBe("");
  });
  it("puts the notice before the work list, and a step only where nothing waits", () => {
    const notice = { title: "Brief", body: "", place: "", id: "", kind: "brief", actions: [{ key: "default", label: "Open" }] };
    const offer = { kind: "job", label: "Draft it", goal: "draft", dir: "/x" };
    const parts = [{ item: "job:a", tier: "now", text: "The login fix can ship", replies: ["Ship"], offer }];
    expect(boxModel({ page: { lead: "", parts }, needs: [need], notice }).question).toMatchObject({ text: "Brief", replies: [{ label: "Open" }, { label: "Dismiss" }] });
    expect(boxModel({ page: { lead: "", parts }, needs: [{ ...need, id: "job:a" }] }).step).toBeUndefined();
    expect(boxModel({ page: { lead: "", parts }, needs: [] })).toMatchObject({ lead: "The login fix can ship", step: { item: "job:a", stage: { at: "offer", label: "Draft it", goal: "draft" } } });
    // A step that came back lacking something goes to June with her words about it.
    const missing = { item: "owed:1", tier: "next", text: "Price", ready: { label: "Write to Olu", text: "", note: "Give me the price.", at: "" } };
    expect(boxSaid(boxModel({ needs: [], page: { lead: "", parts: [missing] } }))).toMatchObject({ item: "owed:1", text: expect.stringContaining("June said: Give me the price.") });
  });
});

describe("what the pill's lit dot is for, in the box", () => {
  it("counts as shown only when the box holds a step's result, a prepared reply or a review", () => {
    const parts = (over: object) => ({ lead: "", parts: [{ item: "task:9", tier: "later", text: "", ...over }] });
    const made = { label: "", text: "Hello", note: "", at: "" };
    expect(boxShowsToRead(boxModel({ needs: [], page: parts({ ready: made }) }))).toBe(true);
    expect(boxShowsToRead(boxModel({ needs: [{ ...need, source: "draft", draft: "Dear Olu" }], page }))).toBe(true);
    expect(boxShowsToRead(boxModel({ needs: [{ ...need, source: "review" }], page }))).toBe(true);
    // Opened for a question, an offer not yet pressed or nothing at all, it has shown none of them.
    expect(boxShowsToRead(boxModel({ needs: [need], page }))).toBe(false);
    expect(boxShowsToRead(boxModel({ needs: [], page: parts({ offer: { kind: "ask", label: "Draft it", goal: "g", dir: "" } }) }))).toBe(false);
    expect(boxShowsToRead(boxModel({ needs: [] }))).toBe(false);
  });
});

