import { describe, expect, it } from "vitest";
import { markdown } from "./markdown";

describe("the hover's markdown", () => {
  it("escapes markup before anything is put back, so a model cannot write a tag", () => {
    const out = markdown('<script>alert("x")</script>');
    expect(out).not.toContain("<script>");
    expect(out).toContain("&lt;script&gt;");
  });

  it("keeps the lines of a ``` block and drops its marks, also while it is being written", () => {
    expect(markdown("Here:\n```text\nHi <Olu>,\n\n- 4 euros\n```\nNot sent.")).toBe("<p>Here:</p><pre>Hi &lt;Olu&gt;,\n\n- 4 euros</pre><p>Not sent.</p>");
    expect(markdown("Here:\n```\nHi")).toBe("<p>Here:</p><pre>Hi</pre>");
    // Marks that open and close on one line are no block, so nothing after them is lost.
    expect(markdown("```npm test```\n\nThen push.")).toContain("npm test");
    expect(markdown("```npm test```\n\nThen push.")).toContain("<p>Then push.</p>");
  });
});
