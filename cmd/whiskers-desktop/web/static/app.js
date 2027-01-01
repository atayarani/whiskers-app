import { collectionReason, collectionSuggestions, renderTagChoices } from "./filing-suggestions.mjs";
import { Call, Events } from "/wails/runtime.js";
import { bookmarkChanges } from "./edit-draft.mjs";
import { initTagManager } from "./tag-manager.mjs";
import { initRaindropPreview } from "./raindrop.mjs";
import { initHealthCorrections } from "./health.mjs";
import { initReviewQueue } from "./review.mjs";
import { initEnrich } from "./enrich.mjs";
import { initHistory } from "./history.mjs";
import { initEditing } from "./editing.mjs";
// Desktop Kit v0.4.0 (b3214d4) · web/tags/tags.mjs
import { createTagFilterState } from "./tags.mjs";

/* bm web ui — vanilla JS. No framework, no build step.
 * Single IIFE; module-scope `state` holds everything. */

(() => {
  "use strict";

  // ---------- state ----------

  const state = {
    data: null,           // { vault, totals, collections, tags, hosts, bookmarks }
    canManage: false,
    canFileCapture: false,
    moving: false,
    selectedCollection: null,  // null = all
    search: "",
    selectedTags: createTagFilterState(),
    viz: "list",
    sidebarCollapsed: localStorage.getItem("bm-sidebar-collapsed") === "1",
    // Set of parent-collection paths whose nested children are currently
    // hidden. Default = empty (everything expanded). Toggle persists.
    collapsedColls: new Set(
      (localStorage.getItem("bm-collapsed-colls") || "")
        .split(",").map((s) => s.trim()).filter(Boolean)
    ),
    // "count" (default, biggest first) or "alpha" (a-z by leaf name).
    // Applies recursively to every level of the collection tree.
    collectionSort: localStorage.getItem("bm-coll-sort") === "alpha" ? "alpha" : "count",
    // "desc" or "asc". Defaults: count→desc (biggest first), alpha→asc (a-z).
    // Click the active field to flip; the chosen direction is remembered per
    // session so flipping count→asc then switching to alpha applies the
    // alpha default direction (not "asc" from count).
    collectionSortDir: localStorage.getItem("bm-coll-sort-dir") === "asc" ? "asc" : "desc",
  };

  function persistCollapsedColls() {
    localStorage.setItem("bm-collapsed-colls", Array.from(state.collapsedColls).join(","));
  }

  // Comparator for collection-tree nodes. "alpha" sorts by leaf name (the
  // segment after the last `/`), so depth-2 children alphabetize among their
  // siblings rather than against the whole path. Direction flips the result.
  function collComparator() {
    const flip = state.collectionSortDir === "asc" ? 1 : -1;
    if (state.collectionSort === "alpha") {
      // For alpha, "asc" = a-z (natural). Flip swaps to z-a.
      return (a, b) => {
        const al = a.name.split("/").pop().toLowerCase();
        const bl = b.name.split("/").pop().toLowerCase();
        const c = al.localeCompare(bl);
        return state.collectionSortDir === "asc" ? c : -c;
      };
    }
    // count: "desc" = biggest first (default). Name is the tiebreaker.
    return (a, b) => {
      const c = b.count - a.count;
      return (c !== 0 ? c : a.name.localeCompare(b.name)) * (state.collectionSortDir === "desc" ? 1 : -1);
    };
  }

  function renderSortToggle() {
    // Active button shows a direction arrow; click active to flip, click
    // inactive to switch field at that field's default direction.
    const arrow = (val) => {
      if (state.collectionSort !== val) return "";
      return state.collectionSortDir === "desc" ? " ↓" : " ↑";
    };
    const opt = (val, label) =>
      `<button data-sort="${val}" class="${state.collectionSort === val ? "active" : ""}" `
      + `aria-pressed="${state.collectionSort === val ? "true" : "false"}" `
      + `title="${state.collectionSort === val ? 'click to flip direction' : `sort by ${label}`}">${label}${arrow(val)}</button>`;
    els.sortToggle.innerHTML =
      `<span class="sort-label">Sort:</span>${opt("count", "count")}${opt("alpha", "a–z")}`;
  }

  // ---------- elements ----------

  const $ = (id) => document.getElementById(id);
  const els = {
    refresh: $("refresh"),
    chooseVault: $("choose-vault"),
    chooseVaultReadOnly: $("choose-vault-read-only"),
    addBookmark: $("add-bookmark"),
    search: $("search"),
    totals: $("totals"),
    sortToggle: $("sort-toggle"),
    hierarchy: $("hierarchy"),
    collectionControls: $("collection-controls"),
    vizTabs: $("viz-tabs"),
    vizPane: $("viz-pane"),
    activeFilters: $("active-filters"),
    list: $("bookmark-list"),
    moveStatus: $("move-status"),
    loading: $("loading"),
    sidebarToggle: $("sidebar-toggle"),
    app: document.querySelector(".app"),
  };

  // Apply persisted sidebar state immediately to avoid layout flash.
  if (state.sidebarCollapsed) els.app.classList.add("sidebar-collapsed");

  // ---------- utils ----------

  const escapeHTML = (s) => String(s ?? "").replace(/[&<>"']/g, (c) =>
    ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c])
  );

  const setLoading = (on) => els.loading.classList.toggle("show", on);

  const debounce = (fn, ms) => {
    let t;
    return (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); };
  };

  const dateOnly = (s) => (s || "").slice(0, 10);

  // ---------- fetch ----------

  // The mode bar always shows whether the vault can change, and why not.
  function renderMode(info) {
    const bar = $("mode-bar");
    bar.hidden = !info.vault && !info.reason;
    bar.classList.toggle("writable", info.writable);
    $("mode-badge").textContent = info.writable ? "Read-write" : "Read-only";
    const test = info.test ? "Test vault. " : "";
    $("mode-reason").textContent = `${test}${info.writable ? info.vault : info.reason ?? ""}${info.notice ? ` ${info.notice}` : ""}`;
    const switchable = info.canChoose && !!info.vault && !info.readOnly;
    $("mode-retry").hidden = !switchable || info.writable || !!info.chosen;
    const toggle = $("mode-toggle");
    toggle.hidden = !switchable;
    toggle.dataset.readOnly = info.chosen ? "false" : "true";
    toggle.textContent = info.chosen ? "Enable editing" : "Open read-only";
    $("backup").hidden = !info.vault;
  }

  async function refreshSettings(connectionState) {
    try {
      const info = await Call.ByName("main.BookmarkView.Status");
      renderMode(info);
      const modes = {
        portable: "Mode: Listener-free reader (read-only)",
        "companion-read-only": "Mode: Go companion (read-only)",
        "companion-managed": "Mode: Go companion (managed)",
        "companion-token-error": "Mode: Go companion (read-only: the desktop token file is missing or not private)",
      };
      $("settings-mode").textContent = modes[info.mode] || `Mode: ${info.mode}`;
      const owners = { app: " (started by this app, stops with it)", service: " (existing service, keeps running)" };
      $("settings-companion").textContent = info.companion
        ? `Companion: ${info.companion}${owners[info.owner] ?? ""}`
        : "Companion: None (one-shot helper)";
      $("settings-vault").textContent = info.vault
        ? `Vault: ${info.vault}`
        : "Vault: None selected";
      if (connectionState) $("settings-state").textContent = connectionState;
      const refreshButton = $("settings-refresh");
      refreshButton.textContent = info.mode === "portable" ? "Reload snapshot" : "Check companion";
      refreshButton.disabled = info.mode === "portable" && !info.vault;
    } catch (e) {
      $("settings-state").textContent = `Status: ${e.message}`;
    }
  }

  let loadQueue = Promise.resolve();
  function loadData() {
    loadQueue = loadQueue.then(refreshData);
    return loadQueue;
  }

  async function refreshData() {
    setLoading(true);
    try {
      const { snapshot, linkedPath } = await Call.ByName("main.BookmarkView.Load");
      if (snapshot) {
        state.data = snapshot;
        const bookmark = linkedPath && snapshot.bookmarks.find(b => b.path === linkedPath);
        if (bookmark) {
          state.selectedCollection = bookmark.collection || null;
          state.selectedTags.clear();
          state.search = els.search.value = "";
          state.viz = "list";
        }
        render();
        if (linkedPath !== undefined) {
          $("bookmark-link-status").textContent = bookmark ? "" : "No matching bookmark in this vault.";
          if (bookmark) {
            const index = filteredBookmarks().findIndex(b => b.path === bookmark.path);
            els.list.children[index]?.focus();
          }
        }
        await refreshSettings("Status: Loaded.");
        await refreshHistory();
      }
    } catch (e) {
      els.list.innerHTML = `<div class="empty">error loading data: ${escapeHTML(e.message)}</div>`;
      await refreshSettings(`Status: Unavailable (${e.message}).`);
    } finally {
      setLoading(false);
    }
  }

  // ---------- filter ----------

  function filteredBookmarks() {
    if (!state.data) return [];
    const search = state.search.trim().toLowerCase();
    const tagFilter = state.selectedTags;
    const coll = state.selectedCollection;
    return state.data.bookmarks.filter((b) => {
      // Trash is excluded from "All bookmarks" — only visible when _trash is
      // explicitly selected. Deleted things shouldn't pollute the active view.
      if (coll === null && b.kind === "trash") return false;
      if (coll && b.collection !== coll) return false;
      if (search) {
        // Title + blurb + URL — URL is critical for inbox items that haven't
        // been enriched yet (often empty title/blurb).
        const hay = (b.title + " " + b.blurb + " " + b.url).toLowerCase();
        if (!hay.includes(search)) return false;
      }
      if (tagFilter.size > 0) {
        for (const t of tagFilter.includes()) if (!b.tags.includes(t)) return false;
      }
      return true;
    });
  }

  // ---------- renderers ----------

  function renderTotals() {
    const t = state.data.totals;
    const counts = [];
    if (t.inbox || t.trashed) {
      const parts = [`${t.filed} filed`];
      if (t.inbox)   parts.push(`${t.inbox} inbox`);
      if (t.trashed) parts.push(`${t.trashed} trashed`);
      counts.push(`<span>${parts.join(" · ")}</span>`);
    } else {
      counts.push(`<span>${t.bookmarks} bookmarks</span>`);
    }
    counts.push(`<span>${t.collections} collections</span>`);
    counts.push(`<span>${t.tags} tags</span>`);
    counts.push(`<span>${t.hosts} hosts</span>`);
    if (t.skipped) counts.push(`<span>${t.skipped} unreadable</span>`);
    els.totals.innerHTML = counts.join("");
  }

  function renderHierarchy() {
    const colls = state.data.collections;
    const userColls = colls.filter((c) => c.kind === "user");
    els.collectionControls.hidden = !state.canFileCapture;
    const userSelected = userColls.some(c => c.name === state.selectedCollection);
    for (const button of els.collectionControls.querySelectorAll('button:not([data-collection-action="create"])')) {
      button.hidden = !userSelected || (button.dataset.collectionAction === "merge" && userColls.length < 2);
    }
    const sysColls = colls.filter((c) => c.kind === "system");
    const total = state.data.totals.bookmarks;   // already excludes trash
    const sel = state.selectedCollection;

    // Build a tree from the flat collection list. A node is `<parent>/<leaf>`
    // when parent is also a known user collection — otherwise it's a root.
    // Skip "orphan" nests (`a/b/` with no `a/` collection) — they fall back
    // to being roots so they still render somewhere.
    const userNames = new Set(userColls.map((c) => c.name));
    const byName = {};
    for (const c of userColls) byName[c.name] = { name: c.name, count: c.count, children: [] };
    const roots = [];
    for (const c of userColls) {
      const slash = c.name.lastIndexOf("/");
      const parent = (slash > 0 && userNames.has(c.name.slice(0, slash))) ? c.name.slice(0, slash) : null;
      if (parent) byName[parent].children.push(byName[c.name]);
      else roots.push(byName[c.name]);
    }

    // Recursive descendant-sum for the roll-up pill on collapsed parents.
    function sumDescendants(node) {
      let s = 0;
      for (const c of node.children) s += c.count + sumDescendants(c);
      return s;
    }

    // Emit one node + (when expanded) its subtree, indented by depth via a
    // CSS custom property so arbitrary depth styles consistently.
    function emit(node, depth, out) {
      const hasKids = node.children.length > 0;
      const collapsed = hasKids && state.collapsedColls.has(node.name);
      const rolled = hasKids ? sumDescendants(node) : 0;
      const extra = rolled > 0
        ? `<span class="nested-roll" title="${rolled} more in nested collections">+${rolled}</span>`
        : "";
      const disc = hasKids
        ? `<span class="disclosure" data-toggle-coll="${escapeHTML(node.name)}" role="button" aria-label="${collapsed ? 'expand' : 'collapse'} ${escapeHTML(node.name)}/" aria-expanded="${collapsed ? 'false' : 'true'}">${collapsed ? '▸' : '▾'}</span>`
        : "";
      const isActive = sel === node.name;
      if (depth === 0) {
        // Top-level: full name, no tree glyph. Has-children → disclosure.
        const kls = hasKids ? "has-children" : "";
        out.push(
          `<a class="${kls}${isActive ? " active" : ""}" data-coll="${escapeHTML(node.name)}">`
          + `<span class="label">${disc}${escapeHTML(node.name)}</span>`
          + `<span class="count">${node.count}${extra}</span></a>`
        );
      } else {
        // Nested at any depth: leaf-only label, indent via --depth, tree
        // glyph only when there's no disclosure (else the disclosure carries
        // the visual cue for "node in tree").
        const leaf = node.name.split("/").pop();
        const tg = hasKids ? "" : `<span class="tree-glyph" aria-hidden="true">└</span>`;
        const kls = "nested" + (hasKids ? " has-children" : "");
        out.push(
          `<a class="${kls}${isActive ? " active" : ""}" data-coll="${escapeHTML(node.name)}" title="${escapeHTML(node.name)}/" style="--depth: ${depth};">`
          + `<span class="label">${tg}${disc}${escapeHTML(leaf)}</span>`
          + `<span class="count">${node.count}${extra}</span></a>`
        );
      }
      if (hasKids && !collapsed) {
        const sorted = [...node.children].sort(cmp);
        for (const c of sorted) emit(c, depth + 1, out);
      }
    }

    // Single comparator shared between roots and all descendant levels.
    const cmp = collComparator();

    const parts = [];
    parts.push(
      `<a class="${sel === null ? "active" : ""}" data-coll="">`
      + `<span class="label">All bookmarks</span>`
      + `<span class="count">${total}</span></a>`
    );
    parts.push(`<div class="group-label">Collections</div>`);
    const sortedRoots = [...roots].sort(cmp);
    for (const root of sortedRoots) emit(root, 0, parts);
    if (sysColls.length) {
      parts.push(`<div class="group-label">System</div>`);
      for (const c of sysColls) {
        let klass = "system";
        if (c.name === "_broken") klass += " broken";
        if (c.name === "_inbox") klass += " inbox";
        if (c.name === "_trash") klass += " trash";
        const isActive = sel === c.name;
        parts.push(
          `<a href="#" class="${klass}${isActive ? " active" : ""}" data-coll="${escapeHTML(c.name)}">`
          + `<span class="label">${c.name === "_trash" ? "Trash" : escapeHTML(c.name)}</span>`
          + `<span class="count">${c.count}</span></a>`
        );
      }
    }
    els.hierarchy.innerHTML = parts.join("");
  }

  // Render a collection path for the bookmark-card meta chip: nested paths
  // get the parent dimmed and the leaf full-strength, so the structure reads
  // at a glance even before you click into it.
  function renderCollChip(collection) {
    const parts = (collection || "").split("/");
    if (parts.length <= 1) return escapeHTML(collection || "");
    const parent = parts.slice(0, -1).join("/");
    const leaf = parts[parts.length - 1];
    return `<span class="coll-parent">${escapeHTML(parent)}/</span>${escapeHTML(leaf)}`;
  }

  function renderActiveFilters() {
    const chips = [];
    if (state.search) {
      chips.push(`<span class="filter-chip" data-clear="search">search: "${escapeHTML(state.search)}"</span>`);
    }
    for (const t of state.selectedTags.includes()) {
      chips.push(`<span class="filter-chip" data-clear-tag="${escapeHTML(t)}">tag: ${escapeHTML(t)}</span>`);
    }
    const n = filteredBookmarks().length;
    const total = state.selectedCollection === "_trash" ? state.data.totals.trashed : state.data.totals.bookmarks;
    const scope = state.selectedCollection ? ` in ${state.selectedCollection}/` : "";
    els.activeFilters.innerHTML = `<span>${n} of ${total}${escapeHTML(scope)}</span>` + chips.join("");
  }

  function renderList() {
    const items = filteredBookmarks();
    if (items.length === 0) {
      els.list.innerHTML = `<div class="empty">no bookmarks match</div>`;
      return;
    }
    // Sort by captured desc
    items.sort((a, b) => (b.captured || "").localeCompare(a.captured || ""));
    const html = items.map((b) => {
      const tags = (b.tags || []).map((t) =>
        `<a class="tag-chip${state.selectedTags.has(t) ? " selected" : ""}" data-tag="${escapeHTML(t)}">${escapeHTML(t)}</a>`
      ).join(" ");
      const isInbox = b.kind === "inbox";
      const isTrash = b.kind === "trash";
      const inboxBadge = isInbox
        ? `<span class="badge-pending" title="Awaiting filing">pending${b.source ? " · " + escapeHTML(b.source) : ""}</span>`
        : "";
      const trashBadge = isTrash
        ? `<span class="badge-trashed" title="${escapeHTML('from ' + (b.trashed_from || 'unknown'))}">trashed${b.trashed_from ? " · from " + escapeHTML(b.trashed_from) : ""}</span>`
        : "";
      const importedColl = isInbox && b.imported_collection
        ? `<span class="imported-coll" title="proposed collection from import">→ ${escapeHTML(b.imported_collection)}</span>`
        : "";
      const needsReview = b.needs_review ? `<span class="needs-review">needs review</span>` : "";
      const statusBroken = b.status === "broken" ? `<span class="status-broken">broken</span>` : "";
      const captured = dateOnly(b.captured);
      const url = escapeHTML(b.url);
      // Title fallback: for inbox without a title, use URL host + path
      const displayTitle = b.title || (isInbox ? (b.host + (b.url ? new URL(b.url).pathname.slice(0, 60) : "")) : b.url);
      const action = isTrash ? "restore" : "trash";
      const actionLabel = isTrash ? "Restore" : "Move to Trash";
      const actionButton = state.canManage && b.revision && (!isTrash || b.trashed_from)
        ? `<button class="bookmark-action" type="button" data-move="${action}" data-path="${escapeHTML(b.path)}" aria-label="${actionLabel}: ${escapeHTML(displayTitle)}">${actionLabel}</button>`
        : "";
      const canChangeCollection = isInbox || (b.kind === "filed" && !b.trashed_from && state.data.collections.some(c => c.kind === "user" && c.name !== b.collection));
      const collectionAction = isInbox ? "File" : "Move";
      const fileButton = state.canFileCapture && canChangeCollection && b.revision
        ? `<button class="bookmark-action" type="button" data-file="${escapeHTML(b.path)}" aria-label="${collectionAction}: ${escapeHTML(displayTitle)}">${collectionAction}…</button>`
        : "";
      const editButton = state.canFileCapture && b.kind === "filed" && b.revision && !b.trashed_from
        ? `<button class="bookmark-action" type="button" data-edit="${escapeHTML(b.path)}" aria-label="Edit: ${escapeHTML(displayTitle)}">Edit…</button>`
        : "";
      return `<article tabindex="-1" class="bm-card${isInbox ? " inbox" : ""}${isTrash ? " trash" : ""}">
  <div class="bm-thumb no-host" aria-hidden="true">${escapeHTML((b.host?.[0] || "·").toUpperCase())}</div>
  <div class="bm-body">
    <div class="bm-title">${escapeHTML(displayTitle)}</div>
    <div class="bm-url">${url}${/^https?:/i.test(b.url) ? ` <button class="bookmark-action" type="button" data-open="${url}" aria-label="Open: ${escapeHTML(displayTitle)}">Open</button>` : ""}</div>
    ${b.blurb ? `<div class="bm-blurb">${escapeHTML(b.blurb)}</div>` : ""}
    <div class="bm-meta">
      <span class="coll" data-coll="${escapeHTML(b.collection)}">${renderCollChip(b.collection)}/</span>
      ${tags}
      ${importedColl}
      ${statusBroken}
      ${needsReview}
      ${inboxBadge}
      ${trashBadge}
      <span>${escapeHTML(captured)}</span>
    </div>
  </div>
  ${fileButton || editButton || actionButton ? `<div class="bookmark-actions">${fileButton}${editButton}${actionButton}</div>` : ""}
</article>`;
    }).join("");
    els.list.innerHTML = html;
  }

  // ---------- viz ----------

  function renderViz() {
    const tabs = els.vizTabs.querySelectorAll("button");
    tabs.forEach((b) => b.classList.toggle("active", b.dataset.viz === state.viz));
    if (state.viz === "list") {
      els.vizPane.hidden = true;
      return;
    }
    els.vizPane.hidden = false;
    if (state.viz === "tags") return renderTagCloud();
    if (state.viz === "sizes") return renderSizes();
    if (state.viz === "timeline") return renderTimeline();
    if (state.viz === "hosts") return renderHosts();
  }

  function renderTagCloud() {
    const tags = state.data.tags;
    if (!tags.length) {
      els.vizPane.innerHTML = `<div class="empty">no tags yet</div>`;
      return;
    }
    const max = Math.log(tags[0].count + 1);
    const min = Math.log(tags[tags.length - 1].count + 1);
    const range = Math.max(0.01, max - min);
    const html = tags.map((t) => {
      const norm = (Math.log(t.count + 1) - min) / range;
      const size = 12 + norm * 20;  // 12px..32px
      const sel = state.selectedTags.has(t.name) ? " selected" : "";
      return `<a class="cloud-tag tag-chip${sel}" data-tag="${escapeHTML(t.name)}" `
        + `style="font-size:${size.toFixed(1)}px;padding:2px 8px">`
        + `${escapeHTML(t.name)}<span class="c">${t.count}</span></a>`;
    }).join("");
    els.vizPane.innerHTML = `<div class="tag-cloud">${html}</div>`;
  }

  function renderSizes() {
    const colls = state.data.collections.filter((c) => c.kind === "user" && c.count > 0);
    if (!colls.length) {
      els.vizPane.innerHTML = `<div class="empty">no collections with bookmarks yet</div>`;
      return;
    }
    const max = colls[0].count;
    const userNames = new Set(colls.map((c) => c.name));
    const html = colls.map((c) => {
      const pct = (c.count / max * 100).toFixed(1);
      const slash = c.name.lastIndexOf("/");
      const isNested = slash > 0 && userNames.has(c.name.slice(0, slash));
      const label = isNested
        ? `<span class="coll-parent">${escapeHTML(c.name.slice(0, slash + 1))}</span>${escapeHTML(c.name.slice(slash + 1))}`
        : escapeHTML(c.name);
      return `<div class="size-row${isNested ? " nested" : ""}" data-coll="${escapeHTML(c.name)}">`
        + `<span class="name">${label}</span>`
        + `<span class="bar"><span class="bar-fill" style="width:${pct}%"></span></span>`
        + `<span class="count">${c.count}</span>`
        + `</div>`;
    }).join("");
    els.vizPane.innerHTML = `<div class="size-list">${html}</div>`;
  }

  function renderTimeline() {
    const items = state.data.bookmarks.filter((b) => b.kind !== "trash" && b.captured);
    if (!items.length) {
      els.vizPane.innerHTML = `<div class="empty">no captured dates</div>`;
      return;
    }
    // Compute date range
    const times = items.map((b) => Date.parse(b.captured)).filter((t) => !isNaN(t));
    if (!times.length) {
      els.vizPane.innerHTML = `<div class="empty">no parseable dates</div>`;
      return;
    }
    const min = Math.min(...times);
    const max = Math.max(...times);
    const W = 820, H = 220, padX = 40, padY = 20;
    const innerW = W - padX * 2;
    const innerH = H - padY * 2;
    const xScale = (t) => padX + (innerW * (t - min) / Math.max(1, max - min));
    // Stable y-jitter from hash
    const yJit = (s) => {
      let h = 0;
      for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) | 0;
      return padY + (Math.abs(h) % 1000) / 1000 * innerH;
    };
    // Axis ticks: ~5
    const ticks = [];
    for (let i = 0; i <= 4; i++) {
      const t = min + (max - min) * i / 4;
      const x = xScale(t);
      const d = new Date(t).toISOString().slice(0, 10);
      ticks.push(`<g class="axis"><line x1="${x}" y1="${padY}" x2="${x}" y2="${H - padY}" stroke-dasharray="2 4"></line>`
        + `<text x="${x}" y="${H - 4}" text-anchor="middle">${d}</text></g>`);
    }
    const dots = items.map((b) => {
      const t = Date.parse(b.captured);
      if (isNaN(t)) return "";
      const x = xScale(t).toFixed(1);
      const y = yJit(b.path || b.url).toFixed(1);
      const title = escapeHTML(`${b.title} — ${dateOnly(b.captured)}`);
      return `<circle cx="${x}" cy="${y}" r="3"><title>${title}</title></circle>`;
    }).join("");
    els.vizPane.innerHTML = `<svg class="timeline" viewBox="0 0 ${W} ${H}" preserveAspectRatio="none">`
      + ticks.join("") + dots + `</svg>`;
  }

  function renderHosts() {
    const hosts = state.data.hosts.slice(0, 20);
    if (!hosts.length) {
      els.vizPane.innerHTML = `<div class="empty">no hosts</div>`;
      return;
    }
    const html = hosts.map((h) =>
      `<div class="host-row"><span class="host-name">${escapeHTML(h.host)}</span>`
      + `<span class="host-count">${h.count}</span></div>`
    ).join("");
    els.vizPane.innerHTML = `<div class="host-list">${html}</div>`;
  }

  // ---------- master render ----------

  function render() {
    if (!state.data) return;
    $("preview-raindrop").hidden = false;
    $("open-health").hidden = false;
    renderTotals();
    renderSortToggle();
    renderHierarchy();
    renderActiveFilters();
    renderList();
    renderViz();
  }

  // ---------- event wiring ----------

  els.refresh.addEventListener("click", reload);

  initTagManager(loadData, (action, source, target) => {
    state.selectedTags.applyChange(action, source, target);
  });
  initRaindropPreview(() => state.canFileCapture, loadData);
  initHealthCorrections(() => state.canFileCapture, loadData);
  initReviewQueue(loadData);
  initEnrich(loadData);
  const refreshHistory = initHistory(loadData);

  els.sortToggle.addEventListener("click", (e) => {
    const btn = e.target.closest("button[data-sort]");
    if (!btn) return;
    const next = btn.dataset.sort;
    if (next !== "count" && next !== "alpha") return;
    if (state.collectionSort === next) {
      // Clicking the active field flips the direction.
      state.collectionSortDir = state.collectionSortDir === "desc" ? "asc" : "desc";
    } else {
      // Switching field: pick that field's natural default direction.
      // count → desc (biggest first); alpha → asc (a-z).
      state.collectionSort = next;
      state.collectionSortDir = next === "count" ? "desc" : "asc";
    }
    localStorage.setItem("bm-coll-sort", state.collectionSort);
    localStorage.setItem("bm-coll-sort-dir", state.collectionSortDir);
    renderSortToggle();
    renderHierarchy();
  });

  function toggleSidebar(force) {
    const next = (typeof force === "boolean") ? force : !state.sidebarCollapsed;
    state.sidebarCollapsed = next;
    els.app.classList.toggle("sidebar-collapsed", next);
    localStorage.setItem("bm-sidebar-collapsed", next ? "1" : "0");
  }

  els.sidebarToggle.addEventListener("click", () => toggleSidebar());

  // 's' anywhere outside an input also toggles
  document.addEventListener("keydown", (e) => {
    if (e.key === "s" && !e.metaKey && !e.ctrlKey && !e.altKey
        && !e.target.closest?.("input, textarea, select, dialog")) {
      toggleSidebar();
    }
  });

  els.search.addEventListener("input", debounce((e) => {
    state.search = e.target.value;
    renderActiveFilters();
    renderList();
  }, 200));

  els.hierarchy.addEventListener("click", (e) => {
    // Disclosure clicks toggle expand/collapse without changing the active
    // collection filter — they must short-circuit before the filter path.
    const disc = e.target.closest("[data-toggle-coll]");
    if (disc) {
      e.preventDefault();
      const name = disc.dataset.toggleColl;
      if (state.collapsedColls.has(name)) state.collapsedColls.delete(name);
      else state.collapsedColls.add(name);
      persistCollapsedColls();
      renderHierarchy();
      return;
    }
    const a = e.target.closest("a[data-coll]");
    if (!a) return;
    e.preventDefault();
    const coll = a.dataset.coll || null;
    state.selectedCollection = coll || null;
    render();
  });

  els.vizTabs.addEventListener("click", (e) => {
    const b = e.target.closest("button[data-viz]");
    if (!b) return;
    state.viz = b.dataset.viz;
    renderViz();
  });

  els.list.addEventListener("click", async (event) => {
    const button = event.target.closest("button[data-move]");
    if (!button || state.moving) return;
    const bookmark = state.data.bookmarks.find((b) => b.path === button.dataset.path);
    if (!bookmark) return;
    const { move } = button.dataset;
    state.moving = true;
    button.disabled = true;
    els.moveStatus.hidden = true;
    try {
      await Call.ByName("main.BookmarkView.Move", move, bookmark.path, bookmark.revision);
      if (move === "restore") state.selectedCollection = bookmark.trashed_from;
      els.moveStatus.textContent = move === "restore" ? "Bookmark restored." : "Bookmark moved to Trash.";
      await loadData();
    } catch (error) {
      els.moveStatus.textContent = error.message;
    } finally {
      button.disabled = false;
      state.moving = false;
      els.moveStatus.hidden = false;
    }
  });

  // Delegate tag, size, and collection filter clicks.
  document.addEventListener("click", (e) => {
    const tagEl = e.target.closest("[data-tag]");
    if (tagEl) {
      state.selectedTags.toggle(tagEl.dataset.tag);
      render();
      return;
    }
    const sizeRow = e.target.closest(".size-row[data-coll]");
    if (sizeRow) {
      state.selectedCollection = sizeRow.dataset.coll;
      state.viz = "list";
      render();
      return;
    }
    const collMeta = e.target.closest(".bm-meta .coll[data-coll]");
    if (collMeta) {
      state.selectedCollection = collMeta.dataset.coll;
      render();
      return;
    }
  });

  els.activeFilters.addEventListener("click", (e) => {
    const clear = e.target.closest("[data-clear]");
    if (clear) {
      state.search = "";
      els.search.value = "";
      renderActiveFilters();
      renderList();
      return;
    }
    const clearTag = e.target.closest("[data-clear-tag]");
    if (clearTag) {
      state.selectedTags.remove(clearTag.dataset.clearTag);
      render();
      return;
    }
  });

  // ---------- desktop capture and filing ----------

  function report(message) {
    els.moveStatus.textContent = message;
    els.moveStatus.hidden = false;
  }

  function onWrite(dialog, form, status, submit) {
    let busy = false;
    dialog.addEventListener("cancel", (event) => { if (busy) event.preventDefault(); });
    form.addEventListener("submit", async (event) => {
      if (event.submitter?.formMethod === "dialog") return;
      event.preventDefault();
      if (busy || form.querySelector('button[type="submit"]:not([formmethod="dialog"])')?.disabled) return;
      busy = true;
      const controls = Array.from(form.querySelectorAll("fieldset:not(:disabled), button:not(:disabled)"))
        .filter(control => !control.parentElement.closest("fieldset"));
      controls.forEach(control => { control.disabled = true; });
      status.textContent = "Saving…";
      try {
        const message = await submit();
        if (message === null) return;
        form.reset();
        dialog.close();
        await loadData();
        report(message);
      } catch (error) {
        status.textContent = error.message;
      } finally {
        busy = false;
        controls.forEach(control => { control.disabled = false; });
      }
    });
  }

  const captureDialog = $("capture-dialog");
  els.addBookmark.addEventListener("click", () => {
    $("capture-status").textContent = "";
    captureDialog.showModal();
  });
  onWrite(captureDialog, $("capture-form"), $("capture-status"), async () => {
    const result = await Call.ByName("main.BookmarkView.CaptureURL", $("capture-url").value, $("capture-title").value);
    if (result.status === "duplicate") return "This URL is already in the vault.";
    state.selectedCollection = "_inbox";
    state.viz = "list";
    return "Bookmark saved to the inbox.";
  });

  // "Open" buttons appear in the list and in dialogs.
  document.addEventListener("click", async (event) => {
    const button = event.target.closest("button[data-open]");
    if (!button) return;
    try {
      await Call.ByName("main.BookmarkView.OpenLink", button.dataset.open);
    } catch (error) {
      report(error.message);
    }
  });

  const filingDialog = $("filing-dialog");
  let filing;
  let filingTags = [];
  const chosenTags = new Set();
  let filingSuggestion;
  let filingCollectionSuggestions = [];
  function renderFilingChoices() {
    renderTagChoices($("filing-tag-choices"), filingSuggestion?.tag_suggestions, filingTags, [...chosenTags], (name, add) => {
      if (add) chosenTags.add(name);
      else chosenTags.delete(name);
      renderFilingTags();
      renderFilingChoices();
    }, $("filing-tag-filter"), "filing-tag");
  }
  const showFilingReason = collectionReason($("filing-collection"), $("filing-suggestion"), "filing-suggestion");
  $("filing-collection").addEventListener("change", () => {
    showFilingReason($("filing-collection").value, filingCollectionSuggestions, !!filingSuggestion);
  });
  function renderFilingTags() {
    const filter = $("filing-tag-filter").value.trim().toLowerCase();
    const shown = filingTags.filter(name => chosenTags.has(name) || name.toLowerCase().includes(filter));
    $("filing-tags").replaceChildren(...shown.map(name => new Option(name, name, false, chosenTags.has(name))));
  }
  $("filing-tag-filter").addEventListener("input", renderFilingTags);
  $("filing-tags").addEventListener("change", () => {
    for (const option of $("filing-tags").options) {
      if (option.selected) chosenTags.add(option.value);
      else chosenTags.delete(option.value);
    }
    renderFilingChoices();
  });
  els.list.addEventListener("click", async (event) => {
    const button = event.target.closest("button[data-file]");
    if (!button || !state.canFileCapture || state.moving) return;
    const bookmark = state.data.bookmarks.find(b => b.path === button.dataset.file);
    if (!bookmark) return;
    state.moving = true;
    button.disabled = true;
    try {
      const moving = bookmark.kind === "filed";
      const options = moving
        ? { collections: state.data.collections.filter(c => c.kind === "user" && c.name !== bookmark.collection).map(c => c.name), tags: [] }
        : await Call.ByName("main.BookmarkView.FilingOptions");
      if (!options.collections.length) throw new Error("This vault has no destination collections.");
      filing = bookmark;
      $("filing-heading").textContent = moving ? "Move bookmark" : "File inbox bookmark";
      $("filing-submit").textContent = moving ? "Move bookmark" : "File bookmark";
      $("filing-bookmark").textContent = moving ? `${bookmark.title || bookmark.url} (${bookmark.collection})` : bookmark.title || bookmark.url;
      // Suggestions are optional. Filing works without them.
      const suggestion = moving ? null : await Call.ByName("main.BookmarkView.SuggestFiling", bookmark.path).catch(() => null);
      filingSuggestion = suggestion;
      filingCollectionSuggestions = collectionSuggestions(suggestion, options.collections, suggestion?.collections ?? []);
      if (suggestion?.reason && filingCollectionSuggestions[0] && !filingCollectionSuggestions[0].reason) {
        filingCollectionSuggestions[0].reason = suggestion.reason;
      }
      const suggested = filingCollectionSuggestions.map(item => item.name);
      const group = (label, names) => {
        const node = document.createElement("optgroup");
        node.label = label;
        node.append(...names.map(name => new Option(name, name)));
        return node;
      };
      $("filing-collection").replaceChildren(new Option("Choose a collection", ""),
        ...(suggested.length ? [group("Suggested", suggested)] : []),
        group("All collections", options.collections.filter(name => !suggested.includes(name))));
      $("filing-suggestion").textContent = "";
      for (const id of ["filing-tags-label", "filing-tag-filter", "filing-tags", "filing-tags-hint"]) $(id).hidden = moving;
      filingTags = options.tags;
      chosenTags.clear();
      for (const name of suggestion?.tags ?? []) if (filingTags.includes(name)) chosenTags.add(name);
      $("filing-tag-filter").value = "";
      renderFilingTags();
      renderFilingChoices();
      $("filing-status").textContent = "";
      filingDialog.showModal();
    } catch (error) {
      report(error.message);
    } finally {
      button.disabled = false;
      state.moving = false;
    }
  });
  onWrite(filingDialog, $("filing-form"), $("filing-status"), async () => {
    const collection = $("filing-collection").value;
    if (filing.kind === "filed") {
      await Call.ByName("main.BookmarkView.MoveToCollection", filing.path, filing.revision, collection);
      return `Moved bookmark to ${collection}.`;
    }
    const tags = [...chosenTags];
    const result = await Call.ByName("main.BookmarkView.FileCapture", filing.path, filing.revision, collection, tags);
    return `Filed ${result.path}.`;
  });

  const mergeDialog = $("merge-dialog");
  const mergeForm = $("merge-form");
  const mergeDestination = $("merge-destination");
  const mergePreview = $("merge-preview");
  const mergeResults = $("merge-results");
  const mergeStatus = $("merge-status");
  const mergeApplyControls = $("merge-apply-controls");
  const mergeConfirm = $("merge-confirm");
  const mergeApply = $("merge-apply");
  let mergeDraft;
  let mergeConfirmation;
  let mergeBusy = false;

  function resetMergeResults() {
    mergeConfirmation = undefined;
    mergeConfirm.checked = false;
    mergeApplyControls.hidden = true;
    mergeApply.disabled = true;
    mergeResults.replaceChildren();
    mergeResults.hidden = true;
    mergeStatus.textContent = "";
  }

  function showMergePreview(from, paths) {
    mergeDraft = {from};
    $("merge-source").textContent = `Source: ${from}`;
    const placeholder = new Option("Choose a collection", "");
    placeholder.disabled = true;
    mergeDestination.replaceChildren(placeholder, ...paths.filter(path => path !== from).map(path => new Option(path, path)));
    mergeDestination.value = "";
    mergeDestination.disabled = false;
    mergePreview.disabled = false;
    resetMergeResults();
    mergeDialog.showModal();
  }

  function mergeSection(label, entries) {
    const heading = document.createElement("h3");
    heading.textContent = `${label} (${entries.length})`;
    mergeResults.append(heading);
    if (!entries.length) return;
    const list = document.createElement("ul");
    for (const entry of entries) {
      const item = document.createElement("li");
      item.textContent = entry;
      list.append(item);
    }
    mergeResults.append(list);
  }

  mergeDestination.addEventListener("change", resetMergeResults);
  mergeConfirm.addEventListener("change", () => {
    mergeApply.disabled = mergeBusy || !mergeConfirmation || !mergeConfirm.checked;
  });
  mergeDialog.addEventListener("cancel", event => { if (mergeBusy) event.preventDefault(); });
  mergeDialog.addEventListener("close", () => { if (!mergeDialog.open) resetMergeResults(); });
  mergeApply.addEventListener("click", async () => {
    if (mergeBusy || !mergeConfirmation || !mergeConfirm.checked) return;
    const token = mergeConfirmation;
    const to = mergeDestination.value;
    mergeBusy = true;
    mergeConfirmation = undefined;
    mergeConfirm.checked = false;
    mergeApplyControls.hidden = true;
    mergePreview.disabled = mergeDestination.disabled = mergeApply.disabled = $("merge-close").disabled = true;
    mergeStatus.textContent = "Applying collection merge…";
    try {
      const res = await Call.ByName("main.BookmarkView.ApplyCollectionMerge", token);
      mergeResults.replaceChildren();
      mergeSection("Moved bookmarks", (res.moved ?? []).map(item => `${item.from} → ${item.to}`));
      mergeSection("Updated inbox hints", res.updatedHints ?? []);
      mergeSection("Updated pending proposals", res.updatedProposals ?? []);
      if (res.failures?.length) {
        mergeSection("Failures", res.failures.map(item => `${item.path}: ${item.error}`));
      }
      if (res.remaining?.length) mergeSection("Not completed", res.remaining);
      mergeResults.hidden = false;
      if (res.sourceRemoved && state.selectedCollection === mergeDraft?.from) {
        state.selectedCollection = to;
      }
      await loadData();
      const removedNote = res.sourceRemoved ? " Removed empty source collection." : " Source collection kept.";
      const moved = `moved ${res.moved?.length ?? 0} bookmarks.${removedNote}`;
      mergeStatus.textContent = res.failures?.length
        ? `Merge incomplete: ${moved} ${res.failures.length} failed. Preview the merge again to finish it.`
        : `Merge complete: ${moved}`;
    } catch (error) {
      mergeStatus.textContent = error.message;
    } finally {
      mergeBusy = false;
      mergePreview.disabled = mergeDestination.disabled = $("merge-close").disabled = false;
    }
  });
  mergeForm.addEventListener("submit", async event => {
    if (event.submitter?.formMethod === "dialog") return;
    event.preventDefault();
    if (mergeBusy || mergePreview.disabled || !mergeDestination.value) return;
    const draft = mergeDraft;
    const to = mergeDestination.value;
    resetMergeResults();
    mergeStatus.textContent = "Reading collections…";
    mergePreview.disabled = mergeDestination.disabled = true;
    try {
      const preview = await Call.ByName("main.BookmarkView.PreviewCollectionMerge", draft.from, to);
      if (mergeDraft !== draft || !mergeDialog.open) return;
      const move = item => `${item.from} → ${item.to}`;
      const reference = item => `${item.path}: ${item.value} → ${to}`;
      const collisions = preview.moves.filter(item => item.collision);
      mergeSection("Bookmark moves", preview.moves.filter(item => !item.collision).map(move));
      mergeSection("Filename collisions (new suffixes will be added)", collisions.map(move));
      mergeSection("Inbox hints", preview.inboxHints.map(reference));
      mergeSection("Pending proposals", preview.proposals.map(reference));
      mergeSection("Not included in the move", preview.excluded);
      if (preview.removesSource) mergeSection("Removed after the move", [`${draft.from}/README.md and the empty collection`]);
      if (preview.skippedPaths.length) mergeSection("Malformed records not checked", preview.skippedPaths);
      const blocked = preview.blocked;
      if (blocked.length) mergeSection("Files to fix first", blocked.map(item => `${item.path}: ${item.error}`));
      mergeResults.hidden = false;
      mergeConfirmation = blocked.length ? undefined : preview.confirmation;
      mergeApplyControls.hidden = !mergeConfirmation;
      mergeConfirm.checked = false;
      mergeApply.disabled = true;
      mergeStatus.textContent = blocked.length ? "This merge cannot be applied yet. Fix the listed files, then preview again."
        : collisions.length ? "Preview ready. Colliding moves will receive hash-suffixed filenames." : "Preview ready. No files changed.";
    } catch (error) {
      if (mergeDraft === draft && mergeDialog.open) mergeStatus.textContent = error.message;
    } finally {
      if (mergeDraft === draft) mergePreview.disabled = mergeDestination.disabled = false;
    }
  });

  const collectionDialog = $("collection-dialog");
  const collectionParent = $("collection-parent");
  const collectionName = $("collection-name");
  const collectionBoundary = $("collection-boundary");
  const collectionStatus = $("collection-status");
  const collectionLabels = {create: "Create collection", rename: "Rename collection", boundary: "Save filing boundary"};
  let collectionDraft;

  els.collectionControls.addEventListener("click", async event => {
    const action = event.target.closest("button")?.dataset.collectionAction;
    if (!action || !state.canFileCapture || state.moving) return;
    const paths = state.data.collections.filter(c => c.kind === "user").map(c => c.name);
    const current = paths.includes(state.selectedCollection) ? state.selectedCollection : ".";
    const creating = action === "create";
    const renaming = action === "rename";
    if (!creating && current === ".") return;
    if (action === "merge") {
      showMergePreview(current, paths);
      return;
    }
    state.moving = true;
    try {
      const preview = creating ? null : await Call.ByName("main.BookmarkView.PreviewCollection", current);
      collectionDraft = {action, path: current, revision: preview?.revision ?? ""};
      $("collection-heading").textContent = action === "boundary" ? "Edit filing boundary" : collectionLabels[action];
      $("collection-submit").textContent = collectionLabels[action];
      $("collection-parent-field").hidden = !creating;
      collectionParent.replaceChildren(new Option("Vault root", "."), ...paths.map(path => new Option(path, path)));
      collectionParent.value = current;
      $("collection-current").hidden = creating;
      $("collection-current").textContent = current;
      $("collection-name-field").hidden = $("collection-name-hint").hidden = !creating && !renaming;
      collectionName.required = creating || renaming;
      collectionName.value = "";
      $("collection-boundary-field").hidden = $("collection-boundary-hint").hidden = renaming;
      collectionBoundary.required = !renaming;
      collectionBoundary.value = renaming ? "" : preview?.boundary ?? "";
      $("collection-children").hidden = !renaming || !preview.children.length;
      $("collection-child-list").replaceChildren(...(renaming ? preview.children.map(path => {
        const item = document.createElement("li");
        item.textContent = path;
        return item;
      }) : []));
      collectionStatus.textContent = "";
      collectionDialog.showModal();
      (action === "boundary" ? collectionBoundary : collectionName).focus();
    } catch (error) {
      report(error.message);
    } finally {
      state.moving = false;
    }
  });

  onWrite(collectionDialog, $("collection-form"), collectionStatus, async () => {
    const {action, path, revision} = collectionDraft;
    const result = await Call.ByName("main.BookmarkView.SaveCollection", action,
      action === "create" ? collectionParent.value : path, revision, collectionName.value, collectionBoundary.value);
    if (action === "rename") {
      state.collapsedColls = new Set(Array.from(state.collapsedColls, name =>
        name === path || name.startsWith(path + "/") ? result.path + name.slice(path.length) : name));
      persistCollapsedColls();
    }
    state.selectedCollection = result.path;
    return `${collectionLabels[action]}: ${result.path}.`;
  });

  const editDialog = $("edit-dialog");
  const editFields = ["title", "url", "description", "notes"];
  const editInputs = $("edit-fields");
  const editStatus = $("edit-status");
  const editReload = $("edit-reload");
  const editSave = $("edit-save");
  const editComparison = $("edit-comparison");
  const editCurrent = $("edit-current");
  let editTarget, editBase;

  function readDraft() {
    return {
      ...Object.fromEntries(editFields.map(field => [field, $(`edit-${field}`).value])),
      tags: Array.from($("edit-tags").selectedOptions, option => option.value),
    };
  }

  function writeDraft(changes) {
    for (const field of editFields) {
      if (field in changes) $(`edit-${field}`).value = changes[field];
    }
    if (changes.tags) {
      for (const option of $("edit-tags").options) option.selected = changes.tags.includes(option.value);
    }
  }

  function showEditPreview(preview, changes = {}) {
    const tags = new Set([...preview.tags, ...(changes.tags || []), ...preview.available_tags]);
    $("edit-tags").replaceChildren(...Array.from(tags, name => new Option(name, name)));
    writeDraft(preview);
    editBase = readDraft();
    writeDraft(changes);
  }

  function compareDraft() {
    editCurrent.replaceChildren();
    const labels = {title: "Title", url: "URL", description: "Description", notes: "Private notes", tags: "Tags"};
    for (const field of Object.keys(bookmarkChanges(editBase, readDraft()))) {
      const row = document.createElement("div");
      const label = document.createElement("strong");
      label.textContent = labels[field];
      const latest = document.createElement("pre");
      latest.textContent = (field === "tags" ? editBase.tags.join(", ") : editBase[field]) || "(empty)";
      const use = document.createElement("button");
      use.type = "button";
      use.textContent = `Use on-disk ${labels[field].toLowerCase()}`;
      use.addEventListener("click", () => {
        writeDraft({ [field]: editBase[field] });
        $(`edit-${field}`).focus();
        compareDraft();
        if (editComparison.hidden) editStatus.textContent = "Your draft matches the on-disk version.";
      });
      row.append(label, latest, use);
      editCurrent.append(row);
    }
    editComparison.hidden = !editCurrent.childElementCount;
  }

  editDialog.addEventListener("cancel", event => {
    if (editInputs.disabled) event.preventDefault();
  });
  editDialog.addEventListener("close", () => {
    $("edit-form").reset();
    $("edit-tags").replaceChildren();
    editCurrent.replaceChildren();
    editComparison.hidden = true;
    editReload.hidden = true;
    editSave.disabled = false;
    editSave.textContent = "Save changes";
    editTarget = editBase = null;
  });
  els.list.addEventListener("click", async (event) => {
    const button = event.target.closest("button[data-edit]");
    if (!button || !state.canFileCapture || state.moving) return;
    const bookmark = state.data.bookmarks.find(b => b.path === button.dataset.edit);
    if (!bookmark) return;
    state.moving = true;
    button.disabled = true;
    try {
      const preview = await Call.ByName("main.BookmarkView.PreviewEdit", bookmark.path, bookmark.revision);
      editTarget = bookmark;
      showEditPreview(preview);
      editStatus.textContent = "";
      editDialog.showModal();
    } catch (error) {
      report(error.message);
    } finally {
      button.disabled = false;
      state.moving = false;
    }
  });
  editReload.addEventListener("click", async () => {
    editInputs.disabled = true;
    editStatus.textContent = "Loading the on-disk version…";
    try {
      const snapshot = await Call.ByName("main.BookmarkView.List");
      if (!snapshot) throw new Error("Could not read the vault.");
      state.data = snapshot;
      render();
      const bookmark = snapshot.bookmarks.find(b => b.path === editTarget.path && b.kind === "filed" && b.revision && !b.trashed_from);
      if (!bookmark) throw new Error("This bookmark is no longer editable at this path.");
      const preview = await Call.ByName("main.BookmarkView.PreviewEdit", bookmark.path, bookmark.revision);
      const changes = bookmarkChanges(editBase, readDraft());
      showEditPreview(preview, changes);
      editTarget = bookmark;
      compareDraft();
      editReload.hidden = true;
      editSave.disabled = false;
      editSave.textContent = "Save my changes";
      editStatus.textContent = editComparison.hidden
        ? "Reloaded. Your draft matches the on-disk version."
        : "Reloaded. Your draft changes are still in the editor. Compare them with the on-disk values before saving.";
    } catch (error) {
      editStatus.textContent = `Could not reload: ${error.message} Your draft is still here.`;
    } finally {
      editInputs.disabled = false;
      if (!editReload.hidden) editReload.focus();
      else if (!editComparison.hidden) $("edit-comparison-heading").focus();
      else $("edit-title").focus();
    }
  });
  onWrite(editDialog, $("edit-form"), editStatus, async () => {
    if (editSave.disabled) return null;
    const changes = bookmarkChanges(editBase, readDraft());
    if (!Object.keys(changes).length) return "No changes to save.";
    const stale = await Call.ByName("main.BookmarkView.EditBookmark", editTarget.path, editTarget.revision, changes);
    if (!stale) return "Bookmark updated.";
    editStatus.textContent = "This bookmark changed on disk. Reload to compare it with your draft.";
    editSave.disabled = true;
    editReload.hidden = false;
    editCurrent.replaceChildren();
    editComparison.hidden = true;
    requestAnimationFrame(() => editReload.focus());
    return null;
  });

  // ---------- boot ----------

  let editingMessage;
  const startEditing = initEditing({
    check: () => Call.ByName("main.BookmarkView.FilingOptions"),
    enable() {
      state.canFileCapture = true;
      for (const button of [els.addBookmark, $("open-enrich"), $("manage-tags"), $("open-review")]) button.hidden = false;
      if (!editingMessage) return; // The first load has not started yet.
      if (els.moveStatus.textContent === editingMessage) els.moveStatus.hidden = true;
      if (state.data) render();
      else void loadData();
    },
    report(message) {
      editingMessage = message;
      report(message);
    },
  });

  // reload also asks for the editing controls again, if they are missing.
  let canEdit = false;
  function reload() {
    if (canEdit) void startEditing();
    return loadData();
  }

  $("settings-refresh").addEventListener("click", async () => {
    const button = $("settings-refresh");
    button.disabled = true;
    try {
      await reload();
    } finally {
      button.disabled = !els.chooseVault.hidden && !state.data;
    }
  });

  // A change of vault or mode reloads the page. That discards previews, selections, and old results.
  async function switchSession(button, method, ...args) {
    button.disabled = true;
    try {
      const changed = await Call.ByName(method, ...args);
      if (changed !== false) location.reload();
    } catch (error) {
      report(error.message);
    } finally {
      button.disabled = false;
    }
  }
  for (const [button, readOnly] of [[els.chooseVault, false], [els.chooseVaultReadOnly, true]]) {
    button.addEventListener("click", () => switchSession(button, "main.BookmarkView.ChooseVault", readOnly));
  }
  $("mode-toggle").addEventListener("click", (event) =>
    switchSession(event.target, "main.BookmarkView.SetReadOnly", event.target.dataset.readOnly === "true"));
  $("mode-retry").addEventListener("click", (event) => switchSession(event.target, "main.BookmarkView.Reconnect"));
  $("backup").addEventListener("click", async (event) => {
    event.target.disabled = true;
    report("Backing up the vault…");
    try {
      report(`Backup verified: ${await Call.ByName("main.BookmarkView.Backup")}`);
    } catch (error) {
      report(error.message);
    } finally {
      event.target.disabled = false;
    }
  });

  Promise.all([
    Call.ByName("main.BookmarkView.CanManage"),
    Call.ByName("main.BookmarkView.CanChooseVault"),
    Call.ByName("main.BookmarkView.CanFileCapture"),
  ]).then(async ([canManage, canChooseVault, canFileCapture]) => {
    state.canManage = canManage;
    canEdit = canFileCapture;
    if (canEdit) await startEditing();
    Events.On("bookmark-link", () => {
      if (!canChooseVault || state.data) void loadData();
    });
    els.chooseVault.hidden = els.chooseVaultReadOnly.hidden = !canChooseVault;
    const info = await Call.ByName("main.BookmarkView.Status");
    if (!canChooseVault || info.vault) {
      await refreshSettings();
      return loadData();
    }
    els.refresh.disabled = true;
    els.list.textContent = "Choose a Whiskers vault to view its bookmarks.";
    await refreshSettings("Status: Choose a vault to load bookmarks.");
  });
})();
