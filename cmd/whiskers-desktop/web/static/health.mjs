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
let renderLinkFinding = item => `${item.status ? `HTTP ${item.status} — ` : ""}${item.bookmarks.map(bookmark).join("\n")}`;

function section(title, items, format, destination = results) {
  const block = document.createElement("section");
  const heading = block.appendChild(document.createElement("h3"));
  heading.textContent = `${title} (${items.length})`;
  if (items.length) {
    const list = block.appendChild(document.createElement("ul"));
    for (const item of items) list.appendChild(document.createElement("li")).append(format(item));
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
      if (items.length) section(label, items, renderLinkFinding, linkResults);
    }
    linkResults.hidden = findings.length === 0;
  } catch (error) {
    if (linkCheck === request && dialog.open) linkStatus.textContent = `Could not check links: ${error.message}`;
  } finally {
    if (linkCheck === request) finishLinkCheck();
  }
});

export function initHealthCorrections(canCorrect, reloadBookmarks) {
  const previewDialog = document.getElementById("broken-move-dialog");
  const previewStatus = document.getElementById("broken-move-status");
  const details = document.getElementById("broken-move-details");
  const confirm = document.getElementById("confirm-broken-move");
  const cancel = document.getElementById("cancel-broken-move");
  let confirmation;
  let request = 0;
  let applying = false;

  async function previewMove(item, httpStatus) {
    const current = ++request;
    confirmation = undefined;
    confirm.disabled = true;
    details.hidden = true;
    previewStatus.textContent = "Reading the proposed correction…";
    previewDialog.showModal();
    try {
      const plan = await Call.ByName("main.BookmarkView.PreviewBrokenMove", item.path, item.revision, httpStatus);
      if (current !== request || !previewDialog.open) return;
      document.getElementById("broken-move-source").textContent = plan.source;
      document.getElementById("broken-move-destination").textContent = plan.destination;
      document.getElementById("broken-move-http").textContent = `HTTP ${plan.httpStatus}`;
      document.getElementById("broken-move-metadata").textContent = `status: broken, broken_at: ${plan.brokenAt}`;
      details.hidden = false;
      previewStatus.textContent = "The vault has not changed.";
      confirmation = plan.confirmation;
      confirm.disabled = false;
    } catch (error) {
      if (current === request && previewDialog.open) previewStatus.textContent = `Could not preview the move: ${error.message}`;
    }
  }

  confirm.addEventListener("click", async () => {
    if (!confirmation || applying) return;
    applying = true;
    confirm.disabled = cancel.disabled = true;
    previewStatus.textContent = "Moving the bookmark…";
    try {
      const result = await Call.ByName("main.BookmarkView.ConfirmBrokenMove", confirmation);
      previewDialog.close();
      linkResults.hidden = true;
      linkResults.replaceChildren();
      linkStatus.textContent = `Moved the bookmark to ${result.path}. Select Check links to get current results.`;
      void loadReport();
      void reloadBookmarks();
      linkButton.focus();
    } catch (error) {
      previewStatus.textContent = `Could not move the bookmark: ${error.message}`;
    } finally {
      confirmation = undefined;
      applying = false;
      cancel.disabled = false;
      if (previewDialog.open) cancel.focus();
    }
  });
  previewDialog.addEventListener("cancel", event => {
    if (applying) event.preventDefault();
  });
  previewDialog.addEventListener("close", () => {
    if (previewDialog.open) return;
    request++;
    confirmation = undefined;
  });

  const renderText = renderLinkFinding;
  renderLinkFinding = finding => {
    if (finding.category !== "confirmed" || !canCorrect()) return renderText(finding);
    const content = document.createDocumentFragment();
    for (const item of finding.bookmarks) {
      const row = document.createElement("div");
      row.textContent = `HTTP ${finding.status} — ${bookmark(item)}`;
      if (item.revision) {
        const button = document.createElement("button");
        button.type = "button";
        button.textContent = "Preview move…";
        button.setAttribute("aria-label", `Preview move: ${bookmark(item)}`);
        button.addEventListener("click", () => void previewMove(item, finding.status));
        row.append(button);
      }
      content.append(row);
    }
    return content;
  };
}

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
