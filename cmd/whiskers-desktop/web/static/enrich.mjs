import { collectionReason as collectionReasonForSelect, collectionSuggestions, renderTagChoices } from "./filing-suggestions.mjs";
import { Call } from "/wails/runtime.js";
import { actionsFor, draftOf, failureLabels, restoreChoice, toApply, useProfile } from "./enrich-draft.mjs";

export function initEnrich(loadData) {
  const $ = id => document.getElementById(id);
  const dialog = $("enrich-dialog");
  const includeFailed = $("enrich-include-failed");
  const status = $("enrich-status");
  const previewButton = $("enrich-preview");
  const applyButton = $("enrich-apply");
  const closeButton = $("enrich-close");
  const listButton = $("enrich-list-failed");
  const retryButton = $("enrich-retry");
  const kindFilter = $("enrich-kind");
  const results = $("enrich-results");

  let previewReq;
  let plan;
  let applying = false;
  let reasonID = 0;

  function actionLabel(entry) {
    if (entry.action === "file") return entry.classification.needs_review ? "File (needs review)" : "File";
    if (entry.action === "defer" && entry.apply?.action === "trash") return "Second capture of this address (move to Trash)";
    if (entry.action === "defer") return "Leave for human review";
    if (entry.action === "fail") return "Page not available";
    if (entry.action === "failed") return "Failed capture";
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
  const draftKey = vault => `whiskers-enrich:${vault}`;
  function readDraftsOf(vault) {
    try {
      return JSON.parse(localStorage.getItem(draftKey(vault))) ?? {};
    } catch {
      return {};
    }
  }
  function saveDraft(entry) {
    const drafts = readDraftsOf(plan.vault);
    const draft = entry.apply ? draftOf(entry, entry.choice) : undefined;
    if (draft) drafts[entry.item.path] = draft;
    else delete drafts[entry.item.path];
    localStorage.setItem(draftKey(plan.vault), JSON.stringify(drafts));
  }

  const actionNames = {
    file: "File in a collection",
    fail: "Record the failure",
    duplicate: "Move the duplicate to Trash",
    trash: "Move to Trash",
  };

  const shown = entry => !kindFilter.value || entry.failure_kind === kindFilter.value;

  // Only visible captures count, so that a filter cannot hide something that is about to change.
  function selected() {
    return (plan?.items ?? []).filter(entry => entry.apply && entry.choice.include && shown(entry));
  }

  function renderKinds() {
    const counts = {};
    for (const entry of plan?.items ?? []) if (entry.failure_kind) counts[entry.failure_kind] = (counts[entry.failure_kind] ?? 0) + 1;
    const before = kindFilter.value;
    kindFilter.replaceChildren(new Option(`All captures (${plan?.items?.length ?? 0})`, ""));
    for (const [kind, label] of Object.entries(failureLabels)) {
      if (counts[kind]) kindFilter.add(new Option(`${label} (${counts[kind]})`, kind));
    }
    kindFilter.value = counts[before] ? before : "";
    kindFilter.parentElement.hidden = !Object.keys(counts).length;
  }

  function updateApply() {
    const count = selected().length;
    applyButton.textContent = `Apply selected (${count})`;
    applyButton.disabled = applying || !!previewReq || count === 0;
    const retry = selected().filter(entry => entry.failure_kind).length;
    retryButton.textContent = `Retry selected (${retry})`;
    retryButton.disabled = applying || !!previewReq || retry === 0;
    retryButton.hidden = kindFilter.parentElement.hidden;
    listButton.disabled = applying || !!previewReq;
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
    const suggested = collectionSuggestions(entry.classification, plan.collections,
      [entry.classification?.collection, ...(entry.classification?.candidates ?? [])]).map(item => item.name);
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
      filing.hidden = entry.choice.action !== "file";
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
      field(li, `Select: ${actionLabel(entry)}`, include).addEventListener("change", () => {
        entry.choice.include = include.checked;
        changed();
      });
      if (entry.failure_kind) {
        const reason = entry.meta?.error || "no reason recorded";
        const tries = entry.item.failure_count ? `; ${entry.item.failure_count} recorded` : "";
        addLine(li, failureLabels[entry.failure_kind], `${reason}${tries}`);
      }
      const actions = actionsFor(entry);
      if (actions.length > 1) {
        const select = control("select");
        select.append(...actions.map(name => new Option(actionNames[name], name)));
        inputs.action = field(li, "Action", select);
        select.addEventListener("change", () => {
          entry.choice.action = select.value;
          entry.choice.include = true;
          changed();
        });
      }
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

    const filing = document.createElement("div");
    if ((entry.manual ?? entry.apply)?.action === "file") {
      li.append(filing);
      if (entry.meta?.profile_url) {
        const profile = field(filing, `Save the creator profile instead: ${entry.meta.profile_url}`, control("input", "checkbox"));
        inputs.profile = profile;
        profile.addEventListener("change", () => {
          entry.choice = useProfile(entry, entry.choice, profile.checked);
          changed();
        });
      }
      inputs.title = field(filing, "Title", control("input", "text"));
      inputs.description = field(filing, "Description", control("textarea"));
      const tagChoices = document.createElement("div");
      filing.append(tagChoices);
      inputs.tags = field(filing, "Tags, separated by commas", control("input", "text"));
      const tagPrefix = `enrich-tag-${++reasonID}`;
      const renderTags = () => {
        const tags = [...new Set(entry.choice.tags.split(",").map(tag => tag.trim()).filter(Boolean))];
        renderTagChoices(tagChoices, entry.classification?.tag_suggestions, plan.tags ?? [], tags, (name, add) => {
          entry.choice.tags = (add ? [...tags, name] : tags.filter(tag => tag !== name)).join(", ");
          changed();
          renderTags();
        }, inputs.tags, tagPrefix);
      };
      inputs.tags.addEventListener("input", () => {
        entry.choice.tags = inputs.tags.value;
        renderTags();
      });
      inputs.collection = field(filing, "Collection", collectionSelect(entry));
      const collectionReason = document.createElement("p");
      filing.append(collectionReason);
      const showReason = collectionReasonForSelect(inputs.collection, collectionReason, `enrich-collection-reason-${++reasonID}`);
      const renderCollectionReason = () => {
        const items = collectionSuggestions(entry.classification, plan.collections,
          [entry.classification?.collection, ...(entry.classification?.candidates ?? [])]);
        showReason(entry.choice.collection, items);
      };
      renderTags();
      renderCollectionReason();
      inputs.confirmed = field(filing, "I checked the collection and tags (file without a review flag)", control("input", "checkbox"));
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
        renderCollectionReason();
        entry.choice.confirmed = !!chosen;
        entry.choice.include = !!chosen;
        if (chosen) entry.choice.action = "file";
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
      for (const node of li.querySelectorAll("input, textarea, select, button:not([data-open])")) node.disabled = true;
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
    list.append(...plan.items.filter(shown).map(renderEntry));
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
    renderKinds();
    updateApply();
    status.textContent = "Select Extract and preview to fetch public pages without changing files.";
    dialog.showModal();
  });

  includeFailed.addEventListener("change", () => {
    if (previewReq || applying) return;
    plan = undefined;
    results.replaceChildren();
    renderKinds();
    updateApply();
    status.textContent = "Queue selection changed. Select Extract and preview before applying.";
  });

  // load replaces the whole list, or with "keep" only the captures that were read again.
  async function load(call, message, done, keep) {
    const before = plan;
    if (!keep) {
      plan = undefined;
      results.replaceChildren();
    }
    includeFailed.disabled = true;
    status.textContent = message;
    previewButton.textContent = "Cancel extraction";
    previewReq = call;
    updateApply();
    try {
      const response = await call;
      if (previewReq !== call || !dialog.open) return;
      const drafts = readDraftsOf(response.vault);
      for (const entry of response.items ?? []) entry.choice = restoreChoice(entry, drafts[entry.item.path]);
      if (keep && before) {
        const fresh = new Map((response.items ?? []).map(entry => [entry.item.path, entry]));
        response.items = before.items.map(entry => fresh.get(entry.item.path) ?? entry);
      }
      plan = response;
      renderKinds();
      status.textContent = done(plan);
      renderPlan();
    } catch (error) {
      if (previewReq === call && dialog.open) status.textContent = `Could not read the captures: ${error.message}`;
    } finally {
      if (previewReq === call) finishPreview();
    }
  }

  function summary(plan) {
    const counts = { file: 0, review: 0, defer: 0, fail: 0, duplicate: 0 };
    for (const entry of plan.items ?? []) {
      if (entry.action in counts) counts[entry.action]++;
      if (entry.action === "file" && entry.classification?.needs_review) counts.review++;
    }
    const skipped = plan.skipped_paths?.length ? ` Skipped unreadable: ${plan.skipped_paths.join(", ")}.` : "";
    return `Preview ready (no files changed): ${counts.file} to file (${counts.review} for review), ${counts.defer} deferred, ${counts.fail} not available, ${counts.duplicate} duplicates.${skipped}`;
  }

  previewButton.addEventListener("click", () => {
    if (applying) return;
    if (previewReq) {
      cancelPreview();
      return;
    }
    void load(Call.ByName("main.BookmarkView.PreviewEnrich", includeFailed.checked, []), "Extracting metadata and classifying…", summary);
  });

  listButton.addEventListener("click", () => {
    if (applying || previewReq) return;
    void load(Call.ByName("main.BookmarkView.ListFailed"), "Reading the failure records…",
      plan => plan.items?.length ? `${plan.items.length} failed captures. No page was requested. Select captures to retry them, file them, or move them to Trash.` : "There are no failed captures.");
  });

  retryButton.addEventListener("click", () => {
    if (applying || previewReq) return;
    const paths = selected().filter(entry => entry.failure_kind).map(entry => entry.item.path);
    if (!paths.length) return;
    void load(Call.ByName("main.BookmarkView.PreviewEnrich", true, paths), `Retrying ${paths.length} capture${paths.length === 1 ? "" : "s"}…`, plan => {
      const loaded = plan.items.filter(entry => paths.includes(entry.item.path) && !entry.action.startsWith("fail")).length;
      return `Retried ${paths.length}: ${loaded} can be read now, ${paths.length - loaded} still failed. No files changed.`;
    }, true);
  });

  kindFilter.addEventListener("change", renderPlan);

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
    kindFilter.disabled = true;
    updateApply();
    for (const node of results.querySelectorAll("input, textarea, select, button:not([data-open])")) node.disabled = true;
    status.textContent = "Applying enrichment…";

    const totals = { filed: 0, review: 0, failed: 0, duplicates: 0, trashed: 0, errors: 0 };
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
          } else if (result.status === "trashed") {
            totals.trashed++;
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
      status.textContent = `Enrichment complete: ${totals.filed} filed (${totals.review} for review), ${skipped} skipped, ${totals.failed} failures recorded, ${totals.duplicates} duplicates, ${totals.trashed} moved to Trash, ${totals.errors} errors.`;
    } catch (error) {
      status.textContent = `Enrichment stopped: ${error.message}`;
    } finally {
      applying = false;
      previewButton.disabled = false;
      includeFailed.disabled = false;
      closeButton.disabled = false;
      kindFilter.disabled = false;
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
