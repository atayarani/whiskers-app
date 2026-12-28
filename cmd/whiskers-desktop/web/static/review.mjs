import { Call } from "/wails/runtime.js";
import { reviewDecision } from "./review-decision.mjs";

export function initReviewQueue(loadData) {
  const $ = id => document.getElementById(id);
  const dialog = $("review-dialog"), form = $("review-form"), fields = $("review-fields");
  const status = $("review-status"), details = $("review-details"), tags = $("review-tags");
  const placement = $("review-placement");
  let queue, item, busy = false;
  let skipped = new Set();

  function line(label, value) {
    const p = document.createElement("p");
    const strong = document.createElement("strong");
    strong.textContent = `${label}: `;
    p.append(strong, document.createTextNode(value || "None"));
    details.append(p);
  }

  function render() {
    item = queue.items.find(entry => !skipped.has(entry.bookmark.path));
    details.replaceChildren();
    tags.replaceChildren(Object.assign(document.createElement("legend"), {textContent: "Approve proposed tags"}));
    $("review-unknown").textContent = "";
    placement.replaceChildren();
    fields.disabled = busy || !item;
    if (!item) {
      status.textContent = skipped.size ? "No more items in this session. Skipped items remain in the queue." : "The review queue is empty.";
      if (queue.skipped_paths?.length) status.textContent += ` Could not review: ${queue.skipped_paths.join(", ")}.`;
      return;
    }
    const bookmark = item.bookmark;
    status.textContent = `Review ${bookmark.path}.` + (queue.skipped_paths?.length ? ` Could not review: ${queue.skipped_paths.join(", ")}.` : "");
    line("Title", bookmark.title);
    line("URL", bookmark.url);
    const open = Object.assign(document.createElement("button"), {type: "button", textContent: "Open page"});
    open.dataset.open = bookmark.url;
    details.append(open);
    line("Description", bookmark.blurb);
    line("Current tags", (bookmark.tags || []).join(", "));
    line("Current collection", bookmark.collection);
    if (bookmark.imported_collection) line("Imported collection", bookmark.imported_collection);
    if (item.confidence != null) line("Confidence", String(item.confidence));
    if (item.proposed_collection) {
      line("Proposed collection", item.proposed_collection.name);
      line("Proposed boundary", item.proposed_collection.description);
      if (!queue.collections.includes(item.proposed_collection.name)) {
        line("Collection not found", "Create the collection separately before selecting it.");
      }
    }
    const known = new Set(Object.keys(queue.tags));
    const unknown = [];
    for (const name of item.proposed_tags || []) {
      if (!known.has(name)) { unknown.push(name); continue; }
      const label = document.createElement("label");
      const input = document.createElement("input");
      input.type = "checkbox";
      input.value = name;
      const canonical = queue.tags[name];
      label.append(input, document.createTextNode(canonical === name ? ` ${name}` : ` ${name} → ${canonical}`));
      tags.append(label);
    }
    if (!(item.proposed_tags || []).length) tags.append(document.createTextNode("No proposed tags."));
    if (unknown.length) $("review-unknown").textContent = `Unregistered proposed tags: ${unknown.join(", ")}. To approve them, skip this item and create them with Manage tags first. Accepting other tags or rejecting proposals will reject them.`;
    placement.add(new Option("Choose a collection", ""));
    for (const name of queue.collections) placement.add(new Option(name, name));
    placement.value = "";
    const hasProposals = !!item.proposed_collection || (item.proposed_tags || []).length > 0;
    $("review-accept").hidden = !!item.proposed_collection || !(item.proposed_tags || []).length;
    $("review-reject").hidden = !hasProposals;
    $("review-confirm-placement").hidden = hasProposals;
    $("review-place").hidden = false;
  }

  async function refresh() {
    queue = await Call.ByName("main.BookmarkView.ReviewQueue");
    render();
  }

  $("open-review").addEventListener("click", async () => {
    if (busy || dialog.open) return;
    skipped = new Set();
    queue = item = null;
    fields.disabled = true;
    status.textContent = "Loading the review queue…";
    dialog.showModal();
    busy = true;
    try { await refresh(); }
    catch (error) { status.textContent = error.message; }
    finally { busy = false; if (queue) render(); }
  });
  $("review-close").addEventListener("click", () => { if (!busy) dialog.close(); });
  dialog.addEventListener("cancel", event => { if (busy) event.preventDefault(); });
  $("review-skip").addEventListener("click", () => {
    if (!busy && item) { skipped.add(item.bookmark.path); render(); }
  });
  form.addEventListener("submit", async event => {
    event.preventDefault();
    if (busy || !item) return;
    let args;
    try {
      args = reviewDecision(item, Object.keys(queue.tags), queue.collections, event.submitter?.value, Array.from(tags.querySelectorAll("input:checked"), input => input.value), placement.value);
      if (args[2].action === "accept-tags") args[2].registry_revision = queue.registry_revision;
    } catch (error) { status.textContent = error.message; return; }
    busy = true;
    fields.disabled = true;
    $("review-close").disabled = true;
    status.textContent = "Saving the review…";
    let saved = false;
    try {
      await Call.ByName("main.BookmarkView.ApplyReview", ...args);
      saved = true;
      await refresh();
      await loadData();
    } catch (error) {
      status.textContent = saved ? `Review saved. Close and reopen the queue to reload. ${error.message}` : error.message;
      if (saved) queue = item = null;
    } finally {
      busy = false;
      fields.disabled = !item;
      $("review-close").disabled = false;
    }
  });
}
