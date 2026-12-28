import { Call } from "/wails/runtime.js";

export function initTagManager(loadData) {
  const $ = id => document.getElementById(id);
  const dialog = $("tag-dialog");
  const form = $("tag-form");
  const fields = $("tag-fields");
  const status = $("tag-status");
  const selects = $("tag-select");
  const action = $("tag-action");
  const nameInput = $("tag-name");
  const valueInput = $("tag-value");
  const target = $("tag-target");
  const submit = $("tag-submit");
  const close = $("tag-close");
  const results = $("tag-results");
  const applyControls = $("tag-apply-controls");
  const confirmBox = $("tag-confirm");
  const applyButton = $("tag-apply");
  let catalog;
  let confirmation;
  let busy = false;

  function choices(select, tags, preferred) {
    select.replaceChildren(...tags.map(tag => new Option(tag.name, tag.name)));
    if (tags.some(tag => tag.name === preferred)) select.value = preferred;
  }

  function renderOptions() {
    const creating = action.value === "create";
    const aliasing = action.value === "alias";
    const naming = creating || action.value === "rename";
    const merging = action.value === "merge";
    const tag = catalog?.tags.find(tag => tag.name === selects.value);
    fields.disabled = busy || !catalog;
    close.disabled = busy;
    $("tag-description").textContent = tag?.description ?? "";
    $("tag-aliases").textContent = tag ? `Aliases: ${tag.aliases.join(", ") || "none"}` : "";
    $("tag-usage").textContent = tag
      ? `Bookmarks: ${tag.bookmarks} · Pending proposals: ${tag.proposals} · Inbox hints: ${tag.inbox}` : "No registered tag selected.";
    nameInput.hidden = $("tag-name-label").hidden = !naming;
    nameInput.disabled = !naming;
    nameInput.required = naming;
    valueInput.hidden = $("tag-value-label").hidden = !creating && !aliasing;
    valueInput.disabled = !creating && !aliasing;
    valueInput.required = creating || aliasing;
    if (tag && merging) choices(target, catalog.tags.filter(item => item.name !== tag.name), target.value);
    target.hidden = $("tag-target-label").hidden = !merging;
    target.disabled = !merging;
    target.required = merging;
    $("tag-value-label").textContent = aliasing ? "New alias" : "Description";
    valueInput.maxLength = aliasing ? 128 : 512;
    submit.textContent = action.selectedOptions[0].textContent;
    submit.disabled = (!creating && !tag) || (merging && !target.value);
    confirmBox.disabled = busy || !confirmation;
    applyButton.disabled = busy || !confirmation || !confirmBox.checked;
  }

  function resetPreview() {
    confirmation = undefined;
    confirmBox.checked = false;
    applyControls.hidden = true;
    applyButton.disabled = true;
    if (!results.hidden) status.textContent = skippedNote(catalog?.skipped).trim();
    results.replaceChildren();
    results.hidden = true;
  }

  function skippedNote(count) {
    return count ? ` Skipped malformed records: ${count}.` : "";
  }

  async function refreshCatalog(preferred) {
    catalog = await Call.ByName("main.BookmarkView.ListTags");
    choices(selects, catalog.tags, preferred);
  }

  function previewSection(title, items) {
    const heading = document.createElement("h3");
    heading.textContent = `${title} (${items.length})`;
    results.append(heading);
    if (!items.length) return;
    const list = document.createElement("ul");
    for (const text of items) {
      const item = document.createElement("li");
      item.textContent = text;
      list.append(item);
    }
    results.append(list);
  }

  $("manage-tags").addEventListener("click", async () => {
    if (busy || dialog.open) return;
    const preferred = selects.value;
    catalog = null;
    action.value = "create";
    nameInput.value = valueInput.value = "";
    resetPreview();
    status.textContent = "Reading tags…";
    busy = true;
    renderOptions();
    dialog.showModal();
    try {
      await refreshCatalog(preferred);
      status.textContent = skippedNote(catalog.skipped).trim();
    } catch (error) {
      status.textContent = error.message;
    } finally {
      busy = false;
      renderOptions();
      (catalog?.tags.length ? selects : nameInput).focus();
      if (!catalog) close.focus();
    }
  });

  action.addEventListener("change", () => {
    nameInput.value = valueInput.value = "";
    renderOptions();
  });
  selects.addEventListener("change", renderOptions);
  fields.addEventListener("input", resetPreview);
  fields.addEventListener("change", resetPreview);
  confirmBox.addEventListener("change", renderOptions);
  dialog.addEventListener("cancel", event => { if (busy) event.preventDefault(); });
  dialog.addEventListener("close", () => { if (!dialog.open) resetPreview(); });

  applyButton.addEventListener("click", async () => {
    if (busy || !confirmation || !confirmBox.checked) return;
    const token = confirmation;
    const source = selects.value;
    const destination = action.value === "rename" ? nameInput.value : action.value === "merge" ? target.value : "";
    busy = true;
    confirmation = undefined;
    confirmBox.checked = false;
    applyControls.hidden = true;
    renderOptions();
    status.textContent = "Applying tag change…";
    let applied = false;
    try {
      const res = await Call.ByName("main.BookmarkView.ApplyTag", token);
      applied = true;
      results.replaceChildren();
      previewSection("Updated files", res.updatedFiles ?? []);
      if (res.failures?.length) {
        previewSection("Files that could not be updated", res.failures.map(item => `${item.path}: ${item.error}`));
      }
      results.hidden = false;
      catalog = null;
      // Keep the same source tag selected if the change must be repeated.
      await refreshCatalog(res.registryUpdated ? destination : source);
      await loadData();
      const count = res.updatedFiles?.length ?? 0;
      status.textContent = (res.registryUpdated
        ? `Tag change applied. Updated ${count} files.`
        : `Tag change incomplete. Updated ${count} files. The old tag is still registered. Fix the listed files, then preview the change again.`) + skippedNote(catalog.skipped);
    } catch (error) {
      status.textContent = applied ? `The tag change ran. Close and reopen to see the result. ${error.message}` : error.message;
    } finally {
      busy = false;
      renderOptions();
    }
  });

  form.addEventListener("submit", async event => {
    if (event.submitter?.formMethod === "dialog") return;
    event.preventDefault();
    if (busy || !catalog || submit.disabled) return;
    const operation = action.value;
    const name = operation === "create" ? nameInput.value : selects.value;
    const destination = operation === "rename" ? nameInput.value : operation === "merge" ? target.value : "";
    const writing = operation === "create" || operation === "alias";
    busy = true;
    resetPreview();
    renderOptions();
    status.textContent = writing ? "Saving tags…" : "Reading tag references…";
    let saved = false;
    try {
      if (writing) {
        await Call.ByName("main.BookmarkView.AddTag", operation, name, valueInput.value, catalog.revision);
        saved = true;
        catalog = null;
        await refreshCatalog(name);
        nameInput.value = valueInput.value = "";
        status.textContent = (operation === "create" ? `Created tag: ${name}.` : `Added alias to ${name}.`) + skippedNote(catalog.skipped);
      } else {
        const preview = await Call.ByName("main.BookmarkView.PreviewTag", operation, name, destination);
        const entry = tag => `${tag.name} (aliases: ${JSON.stringify(tag.aliases)})${tag.description ? `: ${tag.description}` : ""}`;
        previewSection("Tag registry (tags.yaml)", preview.registry.map(change =>
          `${entry(change.before)} → ${change.after ? entry(change.after) : "removed"}`));
        for (const [field, title] of [["tags", "Bookmarks"], ["proposed_tags", "Pending proposals"], ["imported_tags", "Inbox hints"]]) {
          previewSection(title, preview.references.filter(change => change.field === field).map(change =>
            `${change.path}: ${JSON.stringify(change.before)} → ${JSON.stringify(change.after)}`));
        }
        results.hidden = false;
        if (preview.skippedPaths.length) previewSection("Malformed records not checked", preview.skippedPaths);
        const blocked = preview.blocked;
        if (blocked.length) previewSection("Files to fix first", blocked.map(item => `${item.path}: ${item.error}`));
        confirmation = blocked.length ? undefined : preview.confirmation;
        applyControls.hidden = !confirmation;
        confirmBox.checked = false;
        status.textContent = (blocked.length ? "This change cannot be applied yet. Fix the listed files, then preview again." : "Preview ready. No files changed.") + skippedNote(preview.skipped);
      }
    } catch (error) {
      status.textContent = saved ? `Tag saved. Close this dialog to reload. ${error.message}` : error.message;
    } finally {
      busy = false;
      renderOptions();
      (saved || !catalog ? close : results.hidden ? submit : results).focus();
    }
  });
}
