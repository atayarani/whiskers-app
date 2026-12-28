import { Call } from "/wails/runtime.js";

const dialog = document.getElementById("health-dialog");
const refresh = document.getElementById("refresh-health");
const status = document.getElementById("health-status");
const results = document.getElementById("health-results");
let generation = 0;

function section(title, items, format) {
  const block = document.createElement("section");
  const heading = block.appendChild(document.createElement("h3"));
  heading.textContent = `${title} (${items.length})`;
  if (items.length) {
    const list = block.appendChild(document.createElement("ul"));
    for (const item of items) list.appendChild(document.createElement("li")).textContent = format(item);
  }
  results.append(block);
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

document.getElementById("open-health").addEventListener("click", () => {
  dialog.showModal();
  void loadReport();
});
refresh.addEventListener("click", loadReport);
dialog.addEventListener("close", () => {
  if (dialog.open) return;
  generation++;
  results.replaceChildren();
});
