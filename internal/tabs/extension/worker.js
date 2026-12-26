const june = "http://127.0.0.1:6942";

const allowed = async () => (await chrome.permissions.getAll()).origins.filter((o) => !o.startsWith(june));

// Puts the reader into every page of the allowed sites, those already open included. The browser's own list of permissions is the only record of what is allowed.
async function readAllowed(added) {
  const matches = await allowed();
  await chrome.scripting.unregisterContentScripts();
  if (matches.length) await chrome.scripting.registerContentScripts([{ id: "reader", matches, js: ["reader.js"] }]);
  if (!added.length) return;
  for (const tab of await chrome.tabs.query({ url: added })) {
    chrome.scripting.executeScript({ target: { tabId: tab.id }, files: ["reader.js"] }).catch(() => {});
  }
}
chrome.runtime.onInstalled.addListener(async () => readAllowed(await allowed()));
chrome.permissions.onAdded.addListener(({ origins }) => readAllowed(origins));
chrome.permissions.onRemoved.addListener(() => readAllowed([]));

// The button allows the site of the tab in front, or stops it. Both questions are asked at once because the browser takes a request only in the same moment as the press.
chrome.action.onClicked.addListener(async (tab) => {
  const site = { origins: [new URL(tab.url).origin + "/*"] };
  const before = chrome.permissions.contains(site);
  await chrome.permissions.request(site);
  if (!(await before)) return;
  await chrome.permissions.remove(site);
  chrome.action.setBadgeText({ tabId: tab.id, text: "" });
});

// Sends what changed on a page to June and shows on the button whether June took it: "on", "off" when June is paused or keeps out of the site, or "!" when June cannot be reached. The site comes from the browser, so a page cannot claim to be another one.
async function send({ opened, items }, { origin, tab }) {
  if (!(await chrome.permissions.contains({ origins: [origin + "/*"] }))) return "stop";
  let mark = "!";
  try {
    const token = await (await fetch(chrome.runtime.getURL("token"))).text();
    const body = JSON.stringify({ site: new URL(origin).host, opened, items });
    const answer = await fetch(june + "/tabs", { method: "POST", headers: { "X-June-Token": token }, body });
    if (answer.ok) mark = "on";
    if (answer.status === 403) mark = "off";
  } catch {}
  chrome.action.setBadgeText({ tabId: tab.id, text: mark }).catch(() => {});
  return mark === "!" ? "again" : "taken";
}
chrome.runtime.onMessage.addListener((page, sender, reply) => {
  send(page, sender).then(reply, () => reply("again"));
  return true;
});
