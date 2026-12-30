import { Call } from "/wails/runtime.js";
// Desktop Kit v0.4.0 (b3214d4) · web/tags/tags.mjs
import { mountTagManager } from "./tags.mjs";

export function initTagManager(loadData, onTagChange) {
  const $ = id => document.getElementById(id);
  const results = $("tag-results");
  const selects = $("tag-select");
  const nameInput = $("tag-name");
  const skippedNote = count => count ? ` Skipped malformed records: ${count}.` : "";

  function previewSection(container, title, items) {
    const heading = document.createElement("h3");
    heading.textContent = `${title} (${items.length})`;
    container.append(heading);
    if (!items.length) return;
    const list = document.createElement("ul");
    for (const text of items) {
      const item = document.createElement("li");
      item.textContent = text;
      list.append(item);
    }
    container.append(list);
  }

  mountTagManager({
    dialog: $("tag-dialog"),
    openButton: $("manage-tags"),
    form: $("tag-form"),
    fields: $("tag-fields"),
    action: $("tag-action"),
    source: selects,
    name: nameInput,
    nameLabel: $("tag-name-label"),
    value: $("tag-value"),
    valueLabel: $("tag-value-label"),
    target: $("tag-target"),
    targetLabel: $("tag-target-label"),
    submit: $("tag-submit"),
    close: $("tag-close"),
    previewBox: results,
    previewContent: results,
    applyControls: $("tag-apply-controls"),
    confirm: $("tag-confirm"),
    apply: $("tag-apply"),
    status: $("tag-status"),
    valueLabels: { create: "Description", alias: "New alias" },
    valueMaxLength: { create: 512, alias: 128 },
    sortSource: false,
    hideSourceOnCreate: false,
    directActions: ["create", "alias"],
    statusText: {
      loading: "Reading tags…",
      loaded: catalog => skippedNote(catalog?.skipped).trim(),
      loadError: error => error.message,
      reset: catalog => skippedNote(catalog?.skipped).trim(),
      saving: "Saving tags…",
      previewing: "Reading tag references…",
      applying: "Applying tag change…",
      previewReady: (_, catalog) => "Preview ready. No files changed." + skippedNote(catalog?.skipped),
      previewBlocked: (_, catalog) => "This change cannot be applied yet. Fix the listed files, then preview again." + skippedNote(catalog?.skipped),
      submitError: (_, error, saved) => saved ? `Tag saved. Close this dialog to reload. ${error.message}` : error.message,
      applyError: (error, applied) => applied ? `The tag change ran. Close and reopen to see the result. ${error.message}` : error.message,
    },
    loadCatalog: () => Call.ByName("main.BookmarkView.ListTags"),
    submitDirect: ({ action, name, value, catalog }) =>
      Call.ByName("main.BookmarkView.AddTag", action, name, value, catalog.revision).then(() => ({
        selected: name,
        status: reloaded => (action === "create" ? `Created tag: ${name}.` : `Added alias to ${name}.`) + skippedNote(reloaded?.skipped),
      })),
    previewChange: ({ action, source, target }) =>
      Call.ByName("main.BookmarkView.PreviewTag", action, source, target).then(preview => ({
        ...preview,
        canApply: preview.blocked.length === 0,
      })),
    renderPreview(container, preview) {
      const entry = tag => `${tag.name} (aliases: ${JSON.stringify(tag.aliases)})${tag.description ? `: ${tag.description}` : ""}`;
      previewSection(container, "Tag registry (tags.yaml)", preview.registry.map(change =>
        `${entry(change.before)} → ${change.after ? entry(change.after) : "removed"}`));
      for (const [field, title] of [["tags", "Bookmarks"], ["proposed_tags", "Pending proposals"], ["imported_tags", "Inbox hints"]]) {
        previewSection(container, title, preview.references.filter(change => change.field === field).map(change =>
          `${change.path}: ${JSON.stringify(change.before)} → ${JSON.stringify(change.after)}`));
      }
      if (preview.skippedPaths.length) previewSection(container, "Malformed records not checked", preview.skippedPaths);
      if (preview.blocked.length) previewSection(container, "Files to fix first", preview.blocked.map(item => `${item.path}: ${item.error}`));
    },
    async applyChange({ action, source, target, preview }) {
      const res = await Call.ByName("main.BookmarkView.ApplyTag", preview.confirmation);
      return {
        res,
        keepPreview: true,
        clearName: false,
        // Keep the same source tag selected if the change must be repeated.
        selected: res.registryUpdated ? target : source,
        status: reloaded => {
          const count = res.updatedFiles?.length ?? 0;
          return (res.registryUpdated
            ? `Tag change applied. Updated ${count} files.`
            : `Tag change incomplete. Updated ${count} files. The old tag is still registered. Fix the listed files, then preview the change again.`) + skippedNote(reloaded?.skipped);
        },
      };
    },
    onCatalog(catalog) {
      if (catalog) (catalog.tags.length ? selects : nameInput).focus();
    },
    onRender({ tag }) {
      $("tag-description").textContent = tag?.description ?? "";
      $("tag-aliases").textContent = tag ? `Aliases: ${tag.aliases.join(", ") || "none"}` : "";
      $("tag-usage").textContent = tag
        ? `Bookmarks: ${tag.bookmarks} · Pending proposals: ${tag.proposals} · Inbox hints: ${tag.inbox}` : "No registered tag selected.";
    },
    async onApplied({ action, source, target, result, stale, previewContent }) {
      if (!stale) {
        previewSection(previewContent, "Updated files", result.res.updatedFiles ?? []);
        if (result.res.failures?.length) {
          previewSection(previewContent, "Files that could not be updated", result.res.failures.map(item => `${item.path}: ${item.error}`));
        }
        if (result.res.remaining?.length) {
          previewSection(previewContent, "Files not changed", result.res.remaining);
        }
      }
      if (result.res.registryUpdated) onTagChange?.(action, source, target);
      await loadData();
    },
  });
}
