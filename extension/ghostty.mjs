const key = "whiskersGhosttyTheme";
const roles = ["background", "foreground", "accent", "accent-text", "danger", "warning", "selection-bg", "selection-fg"];
const hex = value => typeof value === "string" && /^#?[\da-f]{6}$/i.test(value) ? `#${value.replace(/^#/, "").toLowerCase()}` : null;

function luminance(color) {
  return [0.2126, 0.7152, 0.0722].reduce((sum, weight, i) => {
    const value = Number.parseInt(color.slice(1 + i * 2, 3 + i * 2), 16) / 255;
    return sum + weight * (value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4);
  }, 0);
}

function contrast(a, b) {
  const levels = [luminance(a) + 0.05, luminance(b) + 0.05];
  return Math.max(...levels) / Math.min(...levels);
}

const ink = background => luminance(background) < 0.179 ? "#ffffff" : "#000000";
const readable = (background, ...colors) => colors.find(color => color && contrast(color, background) >= 4.5) ?? ink(background);

export function parseGhosttyTheme(text) {
  const options = new Map();
  const palette = new Map();
  for (const line of text.split(/\r?\n/)) {
    const setting = /^\s*([\w-]+)\s*=\s*(.*?)\s*$/.exec(line);
    if (!setting) continue;
    const [, name, value] = setting;
    if (name === "palette") {
      const entry = /^(\d+|0x[\da-f]+|0o[0-7]+|0b[01]+)\s*=\s*(.*)$/i.exec(value);
      const color = hex(entry?.[2]);
      if (color) palette.set(Number(entry[1]), color);
    } else {
      options.set(name, value);
    }
  }
  const background = hex(options.get("background"));
  const textColor = hex(options.get("foreground"));
  if (!background || !textColor) throw new Error("Choose a Ghostty theme with hexadecimal background and foreground colors.");
  const foreground = readable(background, textColor);
  const accent = readable(background, hex(options.get("cursor-color")), palette.get(4), palette.get(12), palette.get(6), foreground);
  const selection = name => {
    const value = options.get(name);
    if (value === "cell-foreground") return textColor;
    if (value === "cell-background") return background;
    return hex(value);
  };
  const selectionBG = selection("selection-background") ?? foreground;
  return {
    background, foreground, accent, "accent-text": ink(accent),
    danger: readable(background, palette.get(1), palette.get(9), foreground),
    warning: readable(background, palette.get(3), palette.get(11), foreground),
    "selection-bg": selectionBG,
    "selection-fg": readable(selectionBG, selection("selection-foreground"), background),
  };
}

export async function setupGhostty(doc, storage) {
  const root = doc.documentElement;
  const picker = doc.getElementById("ghostty-file");
  const importButton = doc.getElementById("ghostty-import");
  const reset = doc.getElementById("ghostty-reset");
  const status = doc.getElementById("ghostty-status");
  let active = false;
  function apply(theme) {
    active = Boolean(theme && typeof theme.name === "string" && roles.every(role => hex(theme.colors?.[role])));
    for (const role of roles) {
      const property = `--ghostty-${role}`;
      if (active) root.style.setProperty(property, hex(theme.colors[role]));
      else root.style.removeProperty(property);
    }
    if (active) root.dataset.ghostty = ink(hex(theme.colors.background)) === "#ffffff" ? "dark" : "light";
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
