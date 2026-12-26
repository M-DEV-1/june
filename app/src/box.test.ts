import { describe, expect, it } from "vitest";
import { boxModel, boxText } from "./box";

const need = { id: "job:k4", title: "Tidy the invoice export", line: "The invoice export in ledger can drop its old column.", question: "Shall I drop the old column?", dir: "/w/ledger", asks: true };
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
