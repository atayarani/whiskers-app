// Desktop Kit d74cd553a5f8b7452e52110d5d96bfc060a5975e · web/appearance/ghostty.mjs
import { colorScheme, parseGhosttyTheme as parse, restoreGhosttyColors } from "./palette.mjs";

const key = "whiskersGhosttyTheme";
const roles = ["background", "foreground", "accent", "accent-text", "danger", "warning", "selection-bg", "selection-fg"];

export function parseGhosttyTheme(text) {
  const colors = parse(text);
  return Object.fromEntries(roles.map(role => [role, colors[role]]));
}

export async function setupGhostty(doc, storage) {
  const root = doc.documentElement;
  const picker = doc.getElementById("ghostty-file");
  const importButton = doc.getElementById("ghostty-import");
  const reset = doc.getElementById("ghostty-reset");
  const status = doc.getElementById("ghostty-status");
  let active = false;
  function apply(theme) {
    const colors = restoreGhosttyColors(theme?.colors, roles);
    active = Boolean(colors && typeof theme.name === "string");
    for (const role of roles) {
      const property = `--ghostty-${role}`;
      if (active) root.style.setProperty(property, colors[role]);
      else root.style.removeProperty(property);
    }
    if (active) root.dataset.ghostty = colorScheme(colors.background);
    else delete root.dataset.ghostty;
    status.textContent = active ? `Theme: ${theme.name.slice(0, 120)}` : "Default appearance";
    reset.disabled = !active;
  }
  importButton.disabled = true;
  try { apply(await storage.get(key)); } catch { apply(null); }
  importButton.disabled = false;

  importButton.addEventListener("click", () => picker.click());
  picker.addEventListener("change", async () => {
    const file = picker.files[0];
    picker.value = "";
    if (!file) return;
    importButton.disabled = reset.disabled = true;
    try {
      if (file.size > 128 * 1024) throw new Error("Choose a theme file of 128 KiB or less.");
      const theme = { name: file.name.slice(0, 120), colors: parseGhosttyTheme(await file.text()) };
      await storage.set(key, theme);
      apply(theme);
    } catch (error) {
      status.textContent = error.message || "Could not import the theme.";
    } finally {
      importButton.disabled = false;
      reset.disabled = !active;
    }
  });
  reset.addEventListener("click", async () => {
    importButton.disabled = reset.disabled = true;
    try {
      await storage.remove(key);
      apply(null);
    } catch {
      status.textContent = "Could not restore the default appearance.";
    } finally {
      importButton.disabled = false;
      reset.disabled = !active;
    }
  });
}

if (typeof document !== "undefined") {
  const extension = document.documentElement.dataset.themeStorage === "extension";
  const storage = extension ? {
    get: async key => (await chrome.storage.local.get(key))[key],
    set: (key, value) => chrome.storage.local.set({ [key]: value }),
    remove: key => chrome.storage.local.remove(key),
  } : {
    get: key => JSON.parse(localStorage.getItem(key)),
    set: (key, value) => localStorage.setItem(key, JSON.stringify(value)),
    remove: key => localStorage.removeItem(key),
  };
  setupGhostty(document, storage);
}
