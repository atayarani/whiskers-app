import { Call } from "/wails/runtime.js";
import { draftOf, restoreChoice, toApply, useProfile } from "./enrich-draft.mjs";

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
    if (entry.action === "duplicate") return "Duplicate (move to Trash)";
    return entry.action;
  }

  function addLine(parent, label, value) {
    const p = document.createElement("p");
    const strong = document.createElement("strong");
    strong.textContent = `${label}: `;
    p.append(strong, document.createTextNode(value));
    parent.append(p);
  }

  // Unfinished choices stay on this computer until the capture is applied or changes.
  const draftKey = () => `whiskers-enrich:${plan.vault}`;
  function readDrafts() {
    try {
      return JSON.parse(localStorage.getItem(draftKey())) ?? {};
    } catch {
      return {};
    }
  }
  function saveDraft(entry) {
    const drafts = readDrafts();
    const draft = entry.apply ? draftOf(entry, entry.choice) : undefined;
    if (draft) drafts[entry.item.path] = draft;
    else delete drafts[entry.item.path];
    localStorage.setItem(draftKey(), JSON.stringify(drafts));
  }

  function selected() {
    return (plan?.items ?? []).filter(entry => entry.apply && entry.choice.include);
  }

  function updateApply() {
    const count = selected().length;
    applyButton.textContent = `Apply selected (${count})`;
    applyButton.disabled = applying || !!previewReq || count === 0;
  }

  function field(parent, label, control) {
    const wrap = document.createElement("label");
    wrap.className = control.type === "checkbox" ? "enrich-check" : "enrich-field";
    const text = document.createElement("span");
    text.textContent = label;
    if (control.type === "checkbox") wrap.append(control, text);
    else wrap.append(text, control);
    parent.append(wrap);
    return control;
  }

  function control(tag, type) {
    const node = document.createElement(tag);
    if (type) node.type = type;
    return node;
  }

  function collectionSelect(entry) {
    const select = control("select");
    select.add(new Option("Choose a collection…", ""));
    const suggested = [entry.classification?.collection, ...(entry.classification?.candidates ?? [])]
      .filter(name => plan.collections.includes(name));
    for (const [label, names] of [["Suggested", suggested], ["All collections", plan.collections.filter(n => !suggested.includes(n))]]) {
      if (!names.length) continue;
      const group = document.createElement("optgroup");
      group.label = label;
      group.append(...names.map(name => new Option(name, name)));
      select.append(group);
    }
    return select;
  }

  function renderEntry(entry) {
    const li = document.createElement("li");
    const include = control("input", "checkbox");
    const inputs = {};
    const sync = () => {
      include.checked = entry.choice.include;
      for (const [name, node] of Object.entries(inputs)) {
        if (node.type === "checkbox") node.checked = entry.choice[name];
        else node.value = entry.choice[name];
      }
    };
    const changed = () => {
      saveDraft(entry);
      sync();
      updateApply();
    };

    if (entry.apply) {
      field(li, `Apply: ${actionLabel(entry)}`, include).addEventListener("change", () => {
        entry.choice.include = include.checked;
        changed();
      });
    } else {
      addLine(li, actionLabel(entry), entry.result_path ? "applied" : "not applied");
    }
    addLine(li, "Capture", entry.item.path);
    addLine(li, "Saved URL", entry.item.url);
    const open = Object.assign(control("button", "button"), { textContent: "Open page" });
    open.dataset.open = entry.item.url;
    li.append(open);
    if (entry.meta?.kind) addLine(li, "Kind", entry.meta.kind);
    if (entry.meta?.canonical_url && entry.meta.canonical_url !== entry.item.url) {
      addLine(li, "Canonical URL hint (saved URL kept)", entry.meta.canonical_url);
    }

    if (entry.apply?.action === "file") {
      if (entry.meta?.profile_url) {
        const profile = field(li, `Save the creator profile instead: ${entry.meta.profile_url}`, control("input", "checkbox"));
        inputs.profile = profile;
        profile.addEventListener("change", () => {
          entry.choice = useProfile(entry, entry.choice, profile.checked);
          changed();
        });
      }
      inputs.title = field(li, "Title", control("input", "text"));
      inputs.description = field(li, "Description", control("textarea"));
      inputs.tags = field(li, "Tags, separated by commas", control("input", "text"));
      inputs.collection = field(li, "Collection", collectionSelect(entry));
      inputs.confirmed = field(li, "I checked this placement (file without a review flag)", control("input", "checkbox"));
      for (const name of ["title", "description", "tags", "confirmed"]) {
        const node = inputs[name];
        node.addEventListener("input", () => {
          entry.choice[name] = node.type === "checkbox" ? node.checked : node.value;
          saveDraft(entry);
          updateApply();
        });
      }
      inputs.collection.addEventListener("change", () => {
        // Choosing a folder is the user's decision, so it selects and confirms the capture.
        const chosen = inputs.collection.value;
        entry.choice.collection = chosen;
        entry.choice.confirmed = !!chosen;
        entry.choice.include = !!chosen;
        changed();
      });
    }

    const why = entry.classification?.review_reasons;
    if (why?.length) addLine(li, "Why it needs review", why.join("; "));
    if (entry.classification?.strength) addLine(li, "Suggestion strength", entry.classification.strength);
    if (entry.classification?.unmapped_tags?.length) addLine(li, "Unregistered tags", entry.classification.unmapped_tags.join(", "));
    if (entry.classification?.unmapped_collection) addLine(li, "Collection not found", entry.classification.unmapped_collection);
    const consent = entry.item.search_consent;
    if (consent) addLine(li, "Search consent", `${consent.allowed ? "allowed" : "denied"} (${consent.source}; no third-party search run)`);
    if (entry.classification?.reasons?.length) addLine(li, "Details", entry.classification.reasons.join("; "));
    if (entry.result_path) addLine(li, "Saved to", entry.result_path);
    if (entry.apply_error) addLine(li, "Error", entry.apply_error);
    sync();
    if (!entry.apply) {
      for (const node of li.querySelectorAll("input, textarea, select")) node.disabled = true;
    }
    return li;
  }

  function renderPlan() {
    results.replaceChildren();
    if (!plan) {
      applyButton.disabled = true;
      return;
    }
    updateApply();
    if (!plan.items?.length) {
      const p = document.createElement("p");
      p.textContent = includeFailed.checked ? "No inbox or failed captures to enrich." : "The inbox is empty.";
      results.append(p);
      return;
    }
    const list = document.createElement("ul");
    list.append(...plan.items.map(renderEntry));
    results.append(list);
  }

  function finishPreview() {
    previewReq = undefined;
    previewButton.textContent = "Extract and preview";
    includeFailed.disabled = applying;
    closeButton.disabled = applying;
    updateApply();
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
      const drafts = readDrafts();
      for (const entry of items) entry.choice = restoreChoice(entry, drafts[entry.item.path]);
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
    // Check every selected capture first, so that a typing mistake stops the whole batch.
    const work = selected().map(entry => ({ entry, ...toApply(entry, entry.choice, plan.tags) }));
    for (const entry of plan.items ?? []) entry.apply_error = undefined;
    const invalid = work.filter(item => item.error);
    if (invalid.length) {
      for (const item of invalid) item.entry.apply_error = item.error;
      renderPlan();
      status.textContent = `Nothing was applied. Fix ${invalid.length} selected capture${invalid.length === 1 ? "" : "s"}.`;
      return;
    }
    applying = true;
    previewButton.disabled = true;
    applyButton.disabled = true;
    includeFailed.disabled = true;
    closeButton.disabled = true;
    for (const node of results.querySelectorAll("input, textarea, select")) node.disabled = true;
    status.textContent = "Applying enrichment…";

    const totals = { filed: 0, review: 0, failed: 0, duplicates: 0, errors: 0 };
    const skipped = (plan.items ?? []).filter(entry => entry.apply).length - work.length;
    const batch = crypto.randomUUID(); // one undo reverses this whole run
    try {
      for (const { entry, apply } of work) {
        try {
          const result = await Call.ByName("main.BookmarkView.ApplyEnrichment", apply, batch);
          entry.result_path = result.path || "";
          entry.apply = undefined;
          saveDraft(entry);
          if (result.status === "filed") {
            totals.filed++;
            if (result.needs_review) totals.review++;
          } else if (result.status === "failed") {
            totals.failed++;
          } else if (result.status === "duplicate") {
            totals.duplicates++;
          }
        } catch (error) {
          // The capture and the draft stay. A new preview reads the current file.
          entry.apply_error = `${error.message} Select Extract and preview to try again.`;
          entry.apply = undefined;
          totals.errors++;
        }
      }
      applying = false;
      renderPlan();
      await loadData();
      status.textContent = `Enrichment complete: ${totals.filed} filed (${totals.review} for review), ${skipped} skipped, ${totals.failed} moved to _failed/fetch, ${totals.duplicates} duplicates, ${totals.errors} errors.`;
    } catch (error) {
      status.textContent = `Enrichment stopped: ${error.message}`;
    } finally {
      applying = false;
      previewButton.disabled = false;
      includeFailed.disabled = false;
      closeButton.disabled = false;
      updateApply();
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
    applyButton.textContent = "Apply selected (0)";
    applyButton.disabled = true;
  });
}
