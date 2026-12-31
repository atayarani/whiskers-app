// Desktop Kit v0.5.0 (a6e2ba6) · web/appearance/ghostty.mjs
import { mountAppearance, parseGhosttyTheme as parse } from "./palette.mjs";

const key = "whiskersGhosttyTheme";
const roles = ["background", "foreground", "accent", "accent-text", "danger", "warning", "selection-bg", "selection-fg"];

export function parseGhosttyTheme(text) {
  const colors = parse(text);
  return Object.fromEntries(roles.map(role => [role, colors[role]]));
}

export function setupGhostty(doc, storage) {
  return mountAppearance({
    doc,
    select: doc.getElementById("ghostty-mode"),
    fileInput: doc.getElementById("ghostty-file"),
    importButton: doc.getElementById("ghostty-import"),
    removeButton: doc.getElementById("ghostty-reset"),
    status: doc.getElementById("ghostty-status"),
    roles,
    storage: { get: () => storage.get(key), set: state => storage.set(key, state) },
  });
}

if (typeof document !== "undefined") {
  const extension = document.documentElement.dataset.themeStorage === "extension";
  const storage = extension ? {
    get: async key => (await chrome.storage.local.get(key))[key],
    set: (key, value) => chrome.storage.local.set({ [key]: value }),
  } : {
    get: key => JSON.parse(localStorage.getItem(key)),
    set: (key, value) => localStorage.setItem(key, JSON.stringify(value)),
  };
  setupGhostty(document, storage);
}
