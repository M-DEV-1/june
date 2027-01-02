// Runs in the pages of an allowed site and hands the text that changed to worker.js at most once every 10 seconds, with the names the page's own structure gives the place it stands in.
(() => {
  const place = "li,article,section,aside,dialog,[role=listitem],[role=row],[role=option],[role=treeitem],[role=article],[role=region],[role=complementary],[role=tabpanel],[role=dialog],:has(> header):not(body,main)";
  const heads = "h1,h2,h3,h4,h5,h6,[role=heading]";
  const changed = new Map([[document.body, null]]);
  let waiting = true, touched = Date.now();

  // A place is named by its own heading or header, or a title it shows as text, and by its label when that says something else. Both are kept because a message can hold a heading. A list or a log is no place, because its label is the same for every chat.
  const namesOf = (el) => {
    const own = (css) => [...el.querySelectorAll(css)].filter((e) => e.parentElement.closest(place) === el);
    const first = (...texts) => texts.map((t) => (t ?? "").trim().split("\n")[0]).find(Boolean);
    const labels = (el.getAttribute("aria-labelledby") ?? "").split(/\s+/).map((id) => document.getElementById(id)?.innerText ?? "");
    const title = own("[title]").find((e) => e.title.trim() && e.innerText.trim() === e.title.trim());
    const name = first(own(heads)[0]?.innerText, el.querySelector(":scope > header")?.innerText, title?.title);
    const label = first(labels.join(" "), el.getAttribute("aria-label"));
    return [name, name && label?.includes(name) ? "" : label].filter(Boolean);
  };
  const pathOf = (el, known) => {
    const path = [];
    for (let at = el.closest(place); at && path.length < 3; at = at.parentElement?.closest(place)) {
      if (!known.has(at)) known.set(at, namesOf(at));
      path.push(...known.get(at));
    }
    return path.slice(0, 3);
  };
  const block = (el) => {
    while (el.parentElement && getComputedStyle(el).display.startsWith("inline")) el = el.parentElement;
    return el;
  };

  // The address of a link that leaves the site, given after the last of its words so that June can open it. An invisible separator marks it as added, which tabs.go reads. Links within the site, such as the time of a message, words that already are the address and addresses over 300 characters get none.
  const addressAfter = (node) => {
    const a = node.parentElement.closest("a[href]");
    if (!a || !/^https?:$/.test(a.protocol) || a.origin === location.origin || a.href.length > 300 || a.href.replace(/\/$/, "") === a.textContent.trim().replace(/\/$/, "")) return "";
    const rest = document.createTreeWalker(a, NodeFilter.SHOW_TEXT);
    rest.currentNode = node;
    while (rest.nextNode()) if (rest.currentNode.data.trim()) return "";
    return ` \u2063<${a.href}>`;
  };

  // Gathers the visible text of the changed elements, one item for each path, without headers and what the owner is typing. What was put in above text of the same path is old, such as history loaded by scrolling.
  const gather = () => {
    const items = new Map(), known = new Map(), done = new Set();
    for (const [el, next] of changed) {
      if (!el.isConnected) continue;
      const old = !!next?.isConnected && next.tagName === el.tagName && /\p{L}/u.test(next.textContent) && String(pathOf(el, known)) === String(pathOf(next, known));
      const walk = document.createTreeWalker(block(el), NodeFilter.SHOW_TEXT);
      let last;
      while (walk.nextNode()) {
        const node = walk.currentNode, line = block(node.parentElement);
        if (done.has(node) || !node.data.trim() || line.isContentEditable || line.closest(heads + ",header")) continue;
        if (!line.checkVisibility({ visibilityProperty: true, opacityProperty: true })) continue;
        done.add(node);
        const shown = node.data.replace(/\u2063/g, "");
        const text = getComputedStyle(line).whiteSpace.startsWith("pre") ? shown : shown.replace(/\s+/g, " ");
        const path = pathOf(line, known), key = JSON.stringify([path, old]);
        // Words of one sentence stand inside each other's element, while a message and its time stand side by side.
        const joined = last && block(last.parentElement) === line && node.previousSibling?.nodeName !== "BR" && (last.parentElement.contains(node) || node.parentElement.contains(last));
        if (!items.has(key)) items.set(key, { path, old, text: "" });
        items.get(key).text += (joined ? "" : "\n") + text + addressAfter(node);
        last = node;
      }
    }
    return [...items.values()].slice(0, 200).map((i) => ({ ...i, text: i.text.slice(-2000) }));
  };

  const look = async () => {
    const items = gather(), sent = [...changed];
    changed.clear();
    waiting = false;
    if (!items.length) return;
    // An unknown place is a page the owner just opened when they touched it a moment ago, and else someone new who wrote.
    let answer = "stop";
    try {
      answer = await chrome.runtime.sendMessage({ opened: Date.now() - touched < 20000, items });
    } catch {}
    if (answer === "stop") changes.disconnect();
    if (answer !== "again") return;
    for (const [el, next] of sent) if (changed.size < 200) changed.set(el, next);
    wait(60000);
  };
  const wait = (ms) => {
    if (!waiting) setTimeout(look, ms);
    waiting = true;
  };

  const changes = new MutationObserver((records) => {
    for (const { type, target, addedNodes, nextSibling } of records) {
      if (type === "characterData" && target.parentElement) changed.set(target.parentElement, null);
      for (const n of addedNodes) n.nodeType === 1 ? changed.set(n, nextSibling) : target.nodeType === 1 && changed.set(target, null);
    }
    if (changed.size > 200) changed.clear(), changed.set(document.body, null);
    if (changed.size) wait(10000);
  });
  changes.observe(document, { subtree: true, childList: true, characterData: true });
  // What changed while the owner left the page alone is sent before their touch counts, so that a message they click on is not taken for text of a page just opened.
  const touch = () => {
    if (changed.size && Date.now() - touched >= 20000) look();
    touched = Date.now();
  };
  for (const kind of ["wheel", "pointerdown", "keydown"]) addEventListener(kind, touch, { capture: true, passive: true });
  look();
})();
