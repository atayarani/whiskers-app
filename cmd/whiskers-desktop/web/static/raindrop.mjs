import { Call } from "/wails/runtime.js";

export function initRaindropPreview(canMap, reloadBookmarks) {
  const $ = id => document.getElementById(id);
  const dialog = $("raindrop-dialog");
  const fileInput = $("raindrop-file");
  const status = $("raindrop-status");
  const results = $("raindrop-results");
  const entries = $("raindrop-rows");
  const mapping = $("raindrop-mapping");
  const decisions = $("raindrop-decisions");
  const approval = $("raindrop-approval");
  const additions = $("raindrop-additions");
  const queue = $("queue-raindrop");
  const close = $("close-raindrop");
  const progress = $("raindrop-progress");
  const failures = $("raindrop-failures");
  const call = (method, ...args) => Call.ByName(`main.BookmarkView.${method}`, ...args);
  let draft;
  let queueing = false;

  function renderRows(rows, plan) {
    const mapped = new Map(plan?.rows.map(row => [row.url, row]));
    const counts = { new: 0, duplicate: 0, invalid: 0, skipped: 0 };
    const table = document.createDocumentFragment();
    for (const row of rows) {
      counts[row.status]++;
      const approved = row.status === "new" ? mapped.get(row.url) : null;
      const hints = approved || row;
      const tr = table.appendChild(document.createElement("tr"));
      for (const lines of [
        [row.status, row.reason],
        [row.title || "Untitled", row.url],
        [approved ? hints.collection : row.folders?.join(" › "), hints.tags?.join(", "), row.captured],
      ]) {
        tr.insertCell().textContent = lines.filter(Boolean).join("\n");
      }
    }
    entries.replaceChildren(table);
    results.hidden = rows.length === 0;
    status.textContent = Object.entries(counts).map(([label, count]) => `${count} ${label}`).join(" · ");
  }

  function clearApproval() {
    approval.textContent = "";
    additions.hidden = true;
    additions.replaceChildren();
    queue.hidden = true;
    progress.textContent = "";
    failures.replaceChildren();
    failures.hidden = true;
    if (draft?.plan) {
      draft.plan = null;
      renderRows(draft.rows);
    }
  }

  function decisionField(item) {
    const group = document.createElement("fieldset");
    group.className = "raindrop-decision";
    const isTag = item.kind === "tag";
    const legend = document.createElement("legend");
    legend.textContent = `${isTag ? "Tag" : "Folder"}: ${item.source.join(" › ")}`;
    group.append(legend);
    function field(label, tag) {
      const wrapper = document.createElement("label");
      const control = document.createElement(tag);
      wrapper.append(label, control);
      group.append(wrapper);
      return [wrapper, control];
    }
    const [, action] = field("Mapping", "select");
    action.append(new Option("Choose a mapping…", ""), new Option("Use existing", "existing"), new Option("Propose new", "new"), new Option("Skip this hint", "skip"));
    action.value = item.action;
    const [targetLabel, target] = field(isTag ? "Tag name" : "Collection path", "input");
    target.value = item.target;
    const [detailLabel, detail] = field(isTag ? "Tag description" : "Filing boundary", "input");
    detail.maxLength = 512;
    function showFields() {
      targetLabel.hidden = action.value !== "existing" && action.value !== "new";
      detailLabel.hidden = action.value !== "new";
      if (action.value === "existing") target.setAttribute("list", isTag ? "raindrop-tags" : "raindrop-collections");
      else target.removeAttribute("list");
    }
    showFields();
    action.addEventListener("change", showFields);
    decisions.append(group);
    return () => ({ ...item, action: action.value, target: target.value, detail: detail.value });
  }

  function reset() {
    draft = null;
    clearApproval();
    mapping.hidden = true;
    mapping.disabled = false;
    decisions.replaceChildren();
    entries.replaceChildren();
    results.hidden = true;
  }

  $("preview-raindrop").addEventListener("click", () => {
    fileInput.value = "";
    status.textContent = "";
    reset();
    dialog.showModal();
  });
  dialog.addEventListener("cancel", event => {
    if (queueing) event.preventDefault();
  });
  dialog.querySelector("form").addEventListener("submit", event => {
    if (queueing) event.preventDefault();
  });
  dialog.addEventListener("close", () => {
    reset();
    fileInput.value = "";
  });

  fileInput.addEventListener("change", async () => {
    reset();
    const [file] = fileInput.files;
    if (!file) return;
    const isCurrent = () => dialog.open && fileInput.files[0] === file;
    status.textContent = "Reading the export…";
    try {
      if (file.size > 8 * 1024 * 1024) throw new Error("The export exceeds 8 MiB.");
      const source = new TextDecoder("utf-8", { fatal: true }).decode(await file.arrayBuffer());
      if (!isCurrent()) return;
      if (!canMap()) {
        const rows = await call("PreviewRaindrop", source);
        if (isCurrent()) renderRows(rows);
        return;
      }
      const preview = await call("PrepareRaindropMapping", source);
      if (!isCurrent()) return;
      renderRows(preview.rows);
      if (preview.mappingError) {
        status.textContent += `. Mapping unavailable: ${preview.mappingError}`;
        return;
      }
      if (!preview.rows.some(row => row.status === "new")) return;
      $("raindrop-tags").replaceChildren(...preview.vocabulary.tags.map(tag => new Option(tag.name)));
      $("raindrop-collections").replaceChildren(...preview.vocabulary.collections.map(name => new Option(name)));
      draft = { source, rows: preview.rows, read: preview.mappings.map(decisionField) };
      decisions.hidden = !draft.read.length;
      mapping.hidden = false;
    } catch (error) {
      if (isCurrent()) status.textContent = `Could not preview the export: ${error.message}`;
    }
  });

  decisions.addEventListener("input", clearApproval);
  $("approve-raindrop").addEventListener("click", async () => {
    const request = draft;
    if (!request || mapping.disabled) return;
    clearApproval();
    mapping.disabled = true;
    approval.textContent = "Checking the mapping…";
    try {
      const plan = await call("ApproveRaindropMapping", request.source, request.read.map(read => read()));
      if (!dialog.open || draft !== request) return;
      const original = draft.rows.filter(row => row.status === "new");
      if (plan.rows.length !== original.length || plan.rows.some((row, index) => row.url !== original[index].url)) {
        throw new Error("The vault changed. Reopen the export to review the latest preview.");
      }
      draft.plan = plan;
      renderRows(draft.rows, plan);
      for (const item of plan.additions) {
        const li = document.createElement("li");
        li.textContent = `New ${item.kind}: ${item.target} — ${item.detail}`;
        additions.append(li);
      }
      additions.hidden = !plan.additions.length;
      queue.hidden = false;
      queue.disabled = false;
      queue.textContent = "Queue approved bookmarks";
      approval.textContent = `Approved ${plan.rows.length} bookmarks and ${plan.additions.length} vocabulary additions for this preview. No files changed.`;
    } catch (error) {
      if (dialog.open && draft === request) approval.textContent = error.message;
    } finally {
      if (draft === request) mapping.disabled = false;
    }
  });

  queue.addEventListener("click", async () => {
    const plan = draft?.plan;
    if (!plan || queueing) return;
    queueing = mapping.disabled = fileInput.disabled = close.disabled = true;
    approval.textContent = "Approved mapping plan.";
    failures.replaceChildren();
    failures.hidden = true;
    let complete = false;
    const undoID = crypto.randomUUID(); // one undo reverses this whole attempt
    const showFailure = message => {
      const li = document.createElement("li");
      li.textContent = message;
      failures.append(li);
      failures.hidden = false;
    };
    async function batches(kind, items) {
      const counts = { saved: 0, duplicate: 0, failed: 0 };
      const showProgress = done => {
        const action = kind === "rows" ? "Bookmarks" : "Vocabulary";
        progress.textContent = `${action}: ${done} of ${items.length} checked. ${counts.saved} saved, ${counts.duplicate} already present, ${counts.failed} failed.`;
      };
      showProgress(0);
      for (let start = 0; start < items.length; start += 32) {
        const batch = items.slice(start, start + 32);
        const result = await call("QueueRaindropBatch", { [kind]: batch }, undoID);
        if (!Array.isArray(result) || result.length !== batch.length || result.some(item => !Object.hasOwn(counts, item.status))) {
          throw new Error("The companion did not confirm the batch.");
        }
        result.forEach((item, index) => {
          counts[item.status]++;
          if (item.status === "failed") showFailure(`${batch[index].url || batch[index].target}: ${item.error}`);
        });
        showProgress(start + batch.length);
      }
      return counts.failed === 0;
    }
    try {
      const vocabulary = plan.additions.map(({ kind, action, target, detail }) => ({ kind, action, target, detail }));
      if (vocabulary.length && !await batches("additions", vocabulary)) {
        progress.textContent += " No bookmarks were queued in this attempt.";
        return;
      }
      const rows = plan.rows.map(({ url, title, collection, tags, captured, status }) => ({ url, title, collection, tags, captured, status }));
      complete = await batches("rows", rows);
      if (complete) progress.textContent += " Enrichment did not start.";
    } catch (error) {
      showFailure(error.message);
      progress.textContent += " Import stopped before all results arrived. Retry to check the remaining bookmarks.";
    } finally {
      queueing = mapping.disabled = fileInput.disabled = close.disabled = false;
      queue.disabled = complete;
      queue.textContent = complete ? "Import complete" : "Retry approved import";
      void reloadBookmarks();
    }
  });
}
