import { Call } from "/wails/runtime.js";

const dialog = document.getElementById("health-dialog");
const refresh = document.getElementById("refresh-health");
const status = document.getElementById("health-status");
const results = document.getElementById("health-findings");
const linkButton = document.getElementById("check-links");
const linkStatus = document.getElementById("link-check-status");
const linkResults = document.getElementById("link-check-results");
let generation = 0;
let linkCheck;

function section(title, items, format, destination = results) {
  const block = document.createElement("section");
  const heading = block.appendChild(document.createElement("h3"));
  heading.textContent = `${title} (${items.length})`;
  if (items.length) {
    const list = block.appendChild(document.createElement("ul"));
    for (const item of items) list.appendChild(document.createElement("li")).textContent = format(item);
  }
  destination.append(block);
}

const bookmark = item => item.title ? `${item.title} — ${item.path}` : item.path;

async function loadReport() {
  const request = ++generation;
  refresh.disabled = true;
  status.textContent = "Reading the vault…";
  results.replaceChildren();
  try {
    const report = await Call.ByName("main.BookmarkView.HealthReport");
    if (request !== generation || !dialog.open) return;
    section("Possible duplicate groups", report.duplicates ?? [], group => group.map(bookmark).join("\n"));
    section("Missing descriptions", report.missingDescriptions ?? [], bookmark);
    if (!report.tagWarning) {
      section("Unused tags", report.unusedTags ?? [], name => name);
      section("Similar tags", report.similarTags ?? [], pair => pair.join(" ↔ "));
    }
    section("Sparse or empty collections", report.sparseCollections ?? [], item => `${item.name} — ${item.count === 1 ? "1 bookmark" : `${item.count} bookmarks`}`);
    section("Pending reviews", report.pendingReviews ?? [], bookmark);
    const skipped = report.skipped ? ` Unreadable records: ${report.skipped}.` : "";
    status.textContent = `Report refreshed.${skipped}${report.tagWarning ? ` ${report.tagWarning}` : ""}`;
  } catch (error) {
    if (request === generation && dialog.open) status.textContent = `Could not read the report: ${error.message}`;
  } finally {
    if (request === generation) refresh.disabled = false;
  }
}

const linkCategories = [
  ["confirmed", "Confirmed HTTP 404, 410, or 451"],
  ["auth", "Authentication or access restriction"],
  ["rate", "Rate limited"],
  ["transient", "Transient or connection error"],
  ["other", "Other HTTP response"],
  ["skipped", "Skipped by link check policy"],
];

function finishLinkCheck() {
  linkCheck = undefined;
  linkButton.textContent = "Check links";
}

function cancelLinkCheck() {
  if (!linkCheck) return;
  void linkCheck.cancel();
  finishLinkCheck();
  linkStatus.textContent = "Link check canceled.";
}

linkButton.addEventListener("click", async () => {
  if (linkCheck) {
    cancelLinkCheck();
    return;
  }
  linkResults.replaceChildren();
  linkResults.hidden = true;
  linkStatus.textContent = "Checking links…";
  linkButton.textContent = "Cancel link check";
  const request = Call.ByName("main.BookmarkView.CheckLinks");
  linkCheck = request;
  try {
    const report = await request;
    if (linkCheck !== request || !dialog.open) return;
    const findings = report.findings ?? [];
    const skipped = findings.filter(item => item.category === "skipped").length;
    const unreadable = report.unreadable ? ` Unreadable records: ${report.unreadable}.` : "";
    linkStatus.textContent = `Link check complete. ${report.ok} reachable, ${findings.length - skipped} with findings, ${skipped} skipped. ${report.total} unique links.${unreadable}`;
    for (const [category, label] of linkCategories) {
      const items = findings.filter(item => item.category === category);
      if (items.length) section(label, items, item => {
        const detail = item.status ? `HTTP ${item.status} — ` : "";
        return detail + item.bookmarks.map(bookmark).join("\n");
      }, linkResults);
    }
    linkResults.hidden = findings.length === 0;
  } catch (error) {
    if (linkCheck === request && dialog.open) linkStatus.textContent = `Could not check links: ${error.message}`;
  } finally {
    if (linkCheck === request) finishLinkCheck();
  }
});

document.getElementById("open-health").addEventListener("click", () => {
  dialog.showModal();
  void loadReport();
});
refresh.addEventListener("click", loadReport);
dialog.addEventListener("close", () => {
  if (dialog.open) return;
  generation++;
  cancelLinkCheck();
  linkStatus.textContent = "";
  linkResults.hidden = true;
  linkResults.replaceChildren();
  results.replaceChildren();
});
