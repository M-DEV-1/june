import { describe, expect, it } from "vitest";
import { askedParts, boxModel, boxSaid, boxShowsToRead, boxText, shownQuestion, whereOf } from "./box";
import { boxHtml } from "./box-view";
import { esc } from "./markdown";

const need = { id: "job:k4", title: "Tidy the invoice export", line: "Drop the invoice export's old column", about: "The old column in ledger's invoice export is no longer read. A yes removes it.", question: "Shall I drop the old column?", dir: "/w/ledger", asks: true };
const page = { lead: "The invoice export waits on one choice.", bar: "", parts: [{ item: "job:k4", tier: "now", text: "", replies: ["Drop it", "Keep it"], offer: null }] };

describe("what the box says, as sent with the owner's words", () => {
  it("holds every line and choice the box shows, and the item they belong to", () => {
    const box = boxModel({ needs: [need], page, running: 0 });
    const said = boxText(box);
    for (const line of [box.lead, box.question!.text, box.question!.where, need.id, ...box.question!.replies.map((r) => r.label)]) expect(said).toContain(line);
  });

  it("is empty while the box holds the owner's own conversation, which the thread already has", () => {
    const talk = { q: "why", doing: "", a: "Because.", failed: false, detail: "", sources: [], spend: "" };
    expect(boxText(boxModel({ needs: [need], page, running: 0, talk }))).toBe("");
  });
});

describe("a failed question that was typed as an answer", () => {
  it("offers to send the words straight to the job, and only then", async () => {
    const { boxHtml } = await import("./box-view");
    const talk = { q: "Receipts", doing: "", a: "no model", failed: true, detail: "", sources: [], spend: "" };
    expect(boxHtml(boxModel({ needs: [], running: 0, talk: { ...talk, direct: true } }))).toContain("data-direct");
    expect(boxHtml(boxModel({ needs: [], running: 0, talk }))).not.toContain("data-direct");
  });
});

describe("what the chat shows of what the box said", () => {
  it("is the question alone, without the item, the choices or the draft", () => {
    const said = boxText(boxModel({ needs: [need], page, running: 0 }));
    expect(said).toContain("Item: job:k4");
    expect(shownQuestion(said)).toBe(need.line);
    expect(shownQuestion("Nothing needs you.")).toBe("");
  });
});

describe("a conversation in the box", () => {
  it("can be taken to the main window from its second question on", async () => {
    const { boxHtml } = await import("./box-view");
    const talk = { q: "and the second?", doing: "", a: "That one too.", failed: false, detail: "", sources: [], spend: "" };
    expect(boxHtml(boxModel({ needs: [], page, running: 0, talk }))).not.toContain("data-window");
    expect(boxHtml(boxModel({ needs: [], page, running: 0, talk: { ...talk, long: true } }))).toMatch(/data-back>Done<\/button><button type="button" class="more" data-window>/);
  });
});

describe("a step that came back with a note and nothing to read", () => {
  it("makes the field the place to say what is missing", async () => {
    const { boxHtml } = await import("./box-view");
    const ready = { label: "Draft the reply", text: "", note: "I need the date.", at: "" };
    const parts = [{ item: "task:3", tier: "later", text: "Reply to Tomas", replies: null, ready }];
    expect(boxHtml(boxModel({ needs: [], page: { lead: "", parts }, running: 0 }))).toContain(`placeholder="Tell June what is missing"`);
    expect(boxHtml(boxModel({ needs: [], page: { lead: "", parts: [{ ...parts[0], ready: { ...ready, text: "Thursday." } }] }, running: 0 }))).toContain(`placeholder="Ask or tell June"`);
  });
});

describe("what stands in the box's head and what can be copied", () => {
  it("names a step's item, never that nothing needs the owner", () => {
    const parts = [{ item: "task:3", tier: "later", text: "Retry the price list", replies: null, offer: { kind: "ask", label: "Retry it", goal: "g", dir: "" } }];
    const box = boxModel({ needs: [], page: { lead: "", parts }, running: 0 });
    expect([box.lead, box.step?.item]).toEqual(["Retry the price list", "task:3"]);
    expect(boxModel({ needs: [], page: { lead: "", parts }, running: 0, refused: "June could not do that." })).toMatchObject({ lead: "Retry the price list", quiet: "June could not do that." });
  });

  it("shows a review's note though the daemon gives the item an empty draft", async () => {
    const { boxHtml } = await import("./box-view");
    const review = { id: 1, number: 53, url: "u", verdict: { verdict: "not_ready", why: "it drops a row", note: "Please keep the last row." } };
    const needs = [{ id: "review:1", source: "review", review, draft: "", line: "Nightly export", about: "", title: "", question: "", dir: "", asks: false }];
    const box = boxModel({ needs, page: { lead: "", parts: [{ item: "review:1", tier: "now", text: "Nightly export" }] }, running: 0 });
    expect(box.question?.draft).toBe("Please keep the last row.");
    expect(boxHtml(box)).toContain(">Please keep the last row.</textarea>");
  });
});

describe("a press that did not take", () => {
  it("is said by the box itself: in the head row when that is free, under a question when it holds the subject", async () => {
    const { boxHtml } = await import("./box-view");
    const line = "Could not send. Try again.";
    const alone = boxModel({ needs: [], page, running: 0, refused: line });
    const under = boxModel({ needs: [need], page, running: 2, refused: line });
    expect([alone.lead, alone.quiet, under.lead, under.quiet]).toEqual([line, "", "", line]);
    expect(boxHtml(under)).toContain(`<p class="quiet" role="status">${line}</p>`);
    // A typed answer that went out is said the same way, for the eye and for a screen reader.
    expect(boxHtml(boxModel({ needs: [], page, running: 0, sent: "Sent: yes" }))).toContain(`<p class="quiet" role="status">Sent: yes</p>`);
  });
});

describe("a question as the box shows it", () => {
  it("is whole when it is short, keeps its last sentences when it is long, and names its project and pull request", () => {
    const short = "Do you want me to merge #412 now?";
    expect(askedParts(short)).toEqual([short, ""]);
    // What is about to be allowed shows from its start, also when the subject says it, with all of it in the fold.
    const command = `It wants to run this, and needs your yes:\n${"x".repeat(300)} end`;
    expect(askedParts(command, command, true)).toEqual([`${command.slice(0, 240)}…`, command]);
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

  it("has the subject, what it is about and the question itself, with no line over a single one", async () => {
    const { boxHtml } = await import("./box-view");
    const box = boxModel({ needs: [need], page, running: 0 });
    expect(box.lead).toBe("");
    const html = boxHtml(box);
    for (const words of [need.line, need.about, need.question, "ledger"]) expect(html).toContain(esc(words));
    expect(html).not.toContain("<details");
    // The subject is beside the dots, the project beside the buttons, and the way to the list at the end of the field.
    const two = boxHtml(boxModel({ needs: [need, { ...need, id: "job:k5" }], page: { ...page, needs: ["job:k4", "job:k5"] }, running: 0 }));
    expect(two).toContain(`<h1 dir="auto">${esc(need.line)}</h1><small class="count">Two need you.</small></div>`);
    expect(two).toContain(`<small dir="auto">ledger</small></div></div>`);
    expect(two).toMatch(/<button type="button" class="more" aria-label="See everything"[^>]*>→<\/button><\/form>$/);
  });
});

describe("a step June offers, in the box", () => {
  const offer = { kind: "ask", label: "Draft the note", goal: "g", dir: "" };
  const boxOf = (part: object) => boxHtml(boxModel({ needs: [], running: 0, page: { lead: "Two things moved.", parts: [{ item: "task:9", tier: "later", text: "", ...part }] } }));
  it("is its button, then its words while it runs, then what it made with Copy and Done, or a sentence and a way to try again", () => {
    expect(boxOf({ offer })).toContain('data-step="go">Draft the note<');
    expect(boxOf({ offer: null, step_state: "running" })).not.toContain("data-step");
    const failed = boxOf({ offer, step_state: "failed", step_note: "The model did not answer." });
    expect(failed).toContain("The model did not answer.");
    expect(failed).toContain('data-step="go">Try again<');
    const ready = boxOf({ offer: null, ready: { label: "", text: "Hello <Olu>", note: "Not sent.", at: "" } });
    for (const piece of [esc("Hello <Olu>"), "Not sent.", 'data-step="copy"', 'data-step="done"']) expect(ready).toContain(piece);
    expect(boxOf({ offer: null, ready: { label: "", text: "", note: "The job was started.", at: "" } })).not.toContain('data-step="copy"');
    // An answer to what June could not find goes with her words about it.
    const missing = { item: "owed:1", tier: "next", text: "Price", replies: [], offer: null, ready: { label: "Write to Olu", text: "", note: "Give me the price.", at: "" } };
    expect(boxSaid(boxModel({ needs: [], running: 0, page: { lead: "", parts: [missing] } }))).toMatchObject({ item: "owed:1", text: expect.stringContaining("June said: Give me the price.") });
    expect(boxOf({ offer: null })).not.toContain("data-step");
  });
});

describe("what the pill's lit dot is for, in the box", () => {
  it("counts as shown only when the box holds a step's result, a prepared reply or a review", () => {
    const parts = (over: object) => ({ lead: "", parts: [{ item: "task:9", tier: "later", text: "", ...over }] });
    const made = { label: "", text: "Hello", note: "", at: "" };
    expect(boxShowsToRead(boxModel({ needs: [], running: 0, page: parts({ ready: made }) }))).toBe(true);
    expect(boxShowsToRead(boxModel({ needs: [{ ...need, source: "draft", draft: "Dear Olu" }], page, running: 0 }))).toBe(true);
    expect(boxShowsToRead(boxModel({ needs: [{ ...need, source: "review" }], page, running: 0 }))).toBe(true);
    // Opened for a question, an offer not yet pressed or nothing at all, it has shown none of them.
    expect(boxShowsToRead(boxModel({ needs: [need], page, running: 0 }))).toBe(false);
    expect(boxShowsToRead(boxModel({ needs: [], running: 0, page: parts({ offer: { kind: "ask", label: "Draft it", goal: "g", dir: "" } }) }))).toBe(false);
    expect(boxShowsToRead(boxModel({ needs: [], running: 0 }))).toBe(false);
  });
});

describe("a job of June's that ended", () => {
  const failed = { ...need, question: "This job stopped before it was finished.", about: "", asks: false, source: "job" };
  const part = { item: "job:k4", tier: "now", text: need.line, offer: { kind: "job", label: "Try again", goal: need.line, dir: "/w/ledger" } };

  it("shows why it failed with one way to try again and one to put it off, and never says that nothing needs the owner", () => {
    const html = boxHtml(boxModel({ needs: [failed], page: { lead: "", parts: [part] }, running: 0 }));
    expect([...html.matchAll(/<button type="button" [^>]*>([^<]+)<\/button>/g)].map((m) => m[1])).toEqual(["Try again", "Not now", "→"]);
    expect(html).toContain(`<h1 dir="auto">${esc(need.line)}</h1>`);
    expect(html).toContain(failed.question);
    expect(html).not.toContain("Nothing needs you");
    expect(html.split(esc(need.line))).toHaveLength(2);
  });

  it("shows what a finished one did under its own name", () => {
    const ready = { label: "Finished", text: "Dropped the column. All tests pass.", note: "It left its work on the branch june/code-4.", at: "2026-01-01T10:00:00Z" };
    const html = boxHtml(boxModel({ needs: [], page: { lead: "", parts: [{ ...part, tier: "later", offer: null, ready }] }, running: 0 }));
    for (const words of [`<h1 dir="auto">${esc(need.line)}</h1>`, ready.text, ready.note]) expect(html).toContain(words);
  });
});
