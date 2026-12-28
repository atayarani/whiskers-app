import { Call } from "/wails/runtime.js";

export function initEnrich(loadData) {
  const $ = id => document.getElementById(id);
  const dialog = $("enrich-dialog");
  const includeFailed = $("enrich-include-failed");
  const status = $("enrich-status");
  const previewButton = $("enrich-preview");
  const applyButton = $("enrich-apply");
  const closeButton = $("enrich-close");
  const results = $("enrich-results");

  let previewReq;
  let plan;
  let applying = false;

  function actionLabel(entry) {
    if (entry.action === "file") return entry.classification.needs_review ? "File (needs review)" : "File";
    if (entry.action === "defer") return "Leave for human review";
    if (entry.action === "fail") return "Record fetch failure";
    if (entry.action === "duplicate") {
      return entry.item.source_queue === "inbox" ? "Duplicate (move to Trash)" : "Duplicate (already filed)";
    }
    return entry.action;
  }

  function addLine(parent, label, value) {
    const p = document.createElement("p");
    const strong = document.createElement("strong");
    strong.textContent = `${label}: `;
    p.append(strong, document.createTextNode(value));
    parent.append(p);
  }

  function renderPlan() {
    results.replaceChildren();
    if (!plan) {
      applyButton.disabled = true;
      return;
    }
    const items = plan.items ?? [];
    const actionable = items.filter(entry => !!entry.apply).length;
    applyButton.disabled = applying || !!previewReq || actionable === 0;
    if (!items.length) {
      const p = document.createElement("p");
      p.textContent = includeFailed.checked ? "No inbox or failed captures to enrich." : "The inbox is empty.";
      results.append(p);
      return;
    }
    const list = document.createElement("ul");
    for (const entry of items) {
      const li = document.createElement("li");
      addLine(li, actionLabel(entry), entry.item.path);
      addLine(li, "Saved URL", entry.item.url);
      if (entry.meta?.canonical_url && entry.meta.canonical_url !== entry.item.url) {
        addLine(li, "Canonical URL hint (saved URL kept)", entry.meta.canonical_url);
      }
      if (entry.meta?.title) {
        addLine(li, "Title", `${entry.meta.title}${entry.meta.title_source ? ` (${entry.meta.title_source})` : ""}`);
      }
      if (entry.meta?.description) addLine(li, "Description", entry.meta.description);
      if (entry.classification?.collection) addLine(li, "Collection", entry.classification.collection);
      if (entry.classification?.tags?.length) addLine(li, "Tags", entry.classification.tags.join(", "));
      if (entry.classification?.candidates?.length) {
        addLine(li, "Ambiguous candidates", entry.classification.candidates.join(", "));
      }
      if (entry.classification?.unmapped_tags?.length) {
        addLine(li, "Unregistered tags skipped", entry.classification.unmapped_tags.join(", "));
      }
      if (entry.classification?.unmapped_collection) {
        addLine(li, "Missing collection skipped", entry.classification.unmapped_collection);
      }
      const consent = entry.item.search_consent;
      if (consent) {
        addLine(li, "Search consent", `${consent.allowed ? "allowed" : "denied"} (${consent.source}; no third-party search run)`);
      }
      if (entry.classification?.reasons?.length) {
        addLine(li, "Details", entry.classification.reasons.join("; "));
      }
      if (entry.result_path) addLine(li, "Saved to", entry.result_path);
      if (entry.apply_error) addLine(li, "Error", entry.apply_error);
      list.append(li);
    }
    results.append(list);
  }

  function finishPreview() {
    previewReq = undefined;
    previewButton.textContent = "Extract and preview";
    includeFailed.disabled = applying;
    closeButton.disabled = applying;
    applyButton.disabled = applying || !(plan?.items ?? []).some(entry => !!entry.apply);
  }

  function cancelPreview() {
    if (!previewReq) return;
    void previewReq.cancel();
    finishPreview();
    status.textContent = "Extraction canceled. No files changed.";
  }

  $("open-enrich").addEventListener("click", () => {
    if (applying || dialog.open) return;
    plan = undefined;
    includeFailed.checked = false;
    includeFailed.disabled = false;
    results.replaceChildren();
    applyButton.disabled = true;
    status.textContent = "Select Extract and preview to fetch public pages without changing files.";
    dialog.showModal();
  });

  includeFailed.addEventListener("change", () => {
    if (previewReq || applying) return;
    plan = undefined;
    results.replaceChildren();
    applyButton.disabled = true;
    status.textContent = "Queue selection changed. Select Extract and preview before applying.";
  });

  previewButton.addEventListener("click", async () => {
    if (applying) return;
    if (previewReq) {
      cancelPreview();
      return;
    }
    plan = undefined;
    results.replaceChildren();
    applyButton.disabled = true;
    includeFailed.disabled = true;
    status.textContent = "Extracting metadata and classifying…";
    previewButton.textContent = "Cancel extraction";
    const req = Call.ByName("main.BookmarkView.PreviewEnrich", includeFailed.checked);
    previewReq = req;
    try {
      const response = await req;
      if (previewReq !== req || !dialog.open) return;
      plan = response;
      const items = plan.items ?? [];
      const counts = { file: 0, review: 0, defer: 0, fail: 0, duplicate: 0 };
      for (const entry of items) {
        if (entry.action === "file") {
          counts.file++;
          if (entry.classification?.needs_review) counts.review++;
        } else if (entry.action in counts) {
          counts[entry.action]++;
        }
      }
      const skipped = plan.skipped_paths?.length ? ` Skipped unreadable: ${plan.skipped_paths.join(", ")}.` : "";
      status.textContent = `Preview ready (no files changed): ${counts.file} to file (${counts.review} for review), ${counts.defer} deferred, ${counts.fail} fetch failures, ${counts.duplicate} duplicates.${skipped}`;
      renderPlan();
    } catch (error) {
      if (previewReq === req && dialog.open) status.textContent = `Could not preview enrichment: ${error.message}`;
    } finally {
      if (previewReq === req) finishPreview();
    }
  });

  applyButton.addEventListener("click", async () => {
    if (applying || previewReq || !plan) return;
    applying = true;
    previewButton.disabled = true;
    applyButton.disabled = true;
    includeFailed.disabled = true;
    closeButton.disabled = true;
    status.textContent = "Applying enrichment…";

    const totals = { filed: 0, review: 0, deferred: 0, failed: 0, duplicates: 0, errors: 0 };
    try {
      for (const entry of plan.items ?? []) {
        if (!entry.apply) {
          totals.deferred++;
          continue;
        }
        try {
          const result = await Call.ByName("main.BookmarkView.ApplyEnrichment", entry.apply);
          entry.result_path = result.path || "";
          entry.apply = undefined;
          if (result.status === "filed") {
            totals.filed++;
            if (result.needs_review) totals.review++;
          } else if (result.status === "failed") {
            totals.failed++;
          } else if (result.status === "duplicate") {
            totals.duplicates++;
          }
        } catch (error) {
          entry.apply_error = error.message;
          entry.apply = undefined;
          totals.errors++;
        }
      }
      renderPlan();
      await loadData();
      status.textContent = `Enrichment complete: ${totals.filed} filed (${totals.review} for review), ${totals.deferred} left in inbox, ${totals.failed} moved to _failed/fetch, ${totals.duplicates} duplicates, ${totals.errors} errors.`;
    } catch (error) {
      status.textContent = `Enrichment stopped: ${error.message}`;
    } finally {
      applying = false;
      previewButton.disabled = false;
      includeFailed.disabled = false;
      closeButton.disabled = false;
      applyButton.disabled = !(plan?.items ?? []).some(entry => !!entry.apply);
    }
  });

  closeButton.addEventListener("click", () => {
    if (!applying) dialog.close();
  });
  dialog.addEventListener("cancel", event => {
    if (applying) event.preventDefault();
  });
  dialog.addEventListener("close", () => {
    if (dialog.open) return;
    cancelPreview();
    plan = undefined;
    results.replaceChildren();
    status.textContent = "";
    applyButton.disabled = true;
  });
}
