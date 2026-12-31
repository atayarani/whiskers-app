const assert = require("node:assert/strict");
const { test } = require("node:test");

const theme = "background = #101020\nforeground = #f1f1f1\npalette = 4=#99ccff\nconfig-file = /not-read\n";
const file = (name, text = theme, size = text.length) => ({ name, size, text: async () => text });

function element() {
  return {
    children: [], handlers: {},
    addEventListener(event, handler) { this.handlers[event] = handler; },
    append(child) { this.children.push(child); },
    replaceChildren() { this.children = []; },
  };
}

async function open(storage) {
  const { setupGhostty } = await import("../extension/ghostty.mjs");
  const controls = Object.fromEntries(["mode", "file", "import", "reset", "status"].map(name => [name, element()]));
  const colors = new Map();
  const root = { dataset: {}, style: { setProperty: (key, value) => colors.set(key, value), removeProperty: key => colors.delete(key) } };
  const controller = setupGhostty({ documentElement: root, getElementById: id => controls[id.slice(8)], createElement: element }, storage);
  return { controller, controls, colors, root };
}

async function importFiles(view, ...files) {
  view.controls.file.files = files;
  await view.controls.file.handlers.change();
}

test("desktop migrates a legacy theme and manages multiple themes", async () => {
  const { parseGhosttyTheme } = await import("../extension/ghostty.mjs");
  let saved = { name: "Old", colors: parseGhosttyTheme(theme) };
  const storage = { get: () => saved, set: (_key, value) => { saved = structuredClone(value); } };
  const view = await open(storage);
  assert.equal(view.root.dataset.theme, "dark");
  assert.equal(view.root.dataset.ghostty, "dark");
  assert.equal(view.controller.state().active, "old");
  await importFiles(view, file("dark"), file("Second"), file("invalid", "background = url(https://example.test)"));
  assert.equal(view.controls.mode.value, "ghostty:dark");
  assert.equal(view.controls.status.textContent, "Imported 2 themes (1 skipped).");
  assert.equal(saved.themes.length, 3);
  await importFiles(view, file("ＤＡＲＫ"));
  assert.equal(saved.themes.length, 3);
  assert.equal(saved.themes[1].name, "ＤＡＲＫ");
  const before = structuredClone(saved);
  let read = false;
  await importFiles(view, { name: "large", size: 131073, text: () => { read = true; } });
  assert.equal(read, false);
  assert.deepEqual(saved, before);
  assert.match(view.controls.status.textContent, /128 KiB/);
  await view.controls.reset.handlers.click();
  assert.equal(saved.mode, "system");
  assert.equal(saved.themes.length, 2);
  assert.equal(view.root.dataset.ghostty, undefined);
  assert.equal(view.controls.reset.disabled, true);
  const reopened = await open(storage);
  assert.equal(reopened.controller.state().themes.length, 2);
  reopened.controls.mode.value = "mode:light";
  await reopened.controls.mode.handlers.change();
  assert.equal(reopened.root.dataset.theme, "light");
});

test("extension waits for asynchronous storage before enabling controls", async () => {
  let resolve;
  const pending = new Promise(done => { resolve = done; });
  const view = await open({ get: () => pending, set: async () => {} });
  assert.equal(view.controls.mode.disabled, true);
  resolve(null);
  await pending;
  await new Promise(done => setImmediate(done));
  assert.equal(view.controls.mode.disabled, false);
  assert.equal(view.root.dataset.theme, "system");
});

test("desktop built-in foregrounds meet contrast on the main backgrounds", () => {
  const { readFileSync } = require("node:fs");
  const css = readFileSync(require("node:path").join(__dirname, "../cmd/whiskers-desktop/web/static/style.css"), "utf8");
  const pair = name => {
    const match = css.match(new RegExp(`--${name}:\\s*light-dark\\(#([0-9a-f]{6}),\\s*#([0-9a-f]{6})\\)`));
    assert.ok(match, name);
    return match.slice(1);
  };
  const luminance = hex => {
    const rgb = hex.match(/../g).map(value => parseInt(value, 16) / 255)
      .map(value => value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4);
    return rgb[0] * 0.2126 + rgb[1] * 0.7152 + rgb[2] * 0.0722;
  };
  for (const fg of ["ctp-text", "accent", "broken", "warning-text"]) {
    for (const bg of ["ctp-base", "ctp-mantle"]) {
      const foregrounds = pair(fg), backgrounds = pair(bg);
      for (let i = 0; i < 2; i++) {
        const [low, high] = [luminance(foregrounds[i]), luminance(backgrounds[i])].sort((a, b) => a - b);
        assert.ok((high + 0.05) / (low + 0.05) >= 4.5, `${fg} on ${bg}, scheme ${i}`);
      }
    }
  }
});

test("theme limit permits updates without adding another theme", async () => {
  const { parseGhosttyTheme } = await import("../extension/ghostty.mjs");
  const colors = parseGhosttyTheme(theme);
  let saved = { mode: "system", active: "theme 0", themes: Array.from({ length: 64 }, (_, i) => ({ name: `theme ${i}`, colors })) };
  const view = await open({ get: () => saved, set: (_key, value) => { saved = structuredClone(value); } });
  await importFiles(view, file("extra"));
  assert.equal(saved.themes.length, 64);
  assert.equal(saved.mode, "system");
  assert.match(view.controls.status.textContent, /64/);
  await importFiles(view, file("THEME 0"));
  assert.equal(saved.themes.length, 64);
  assert.equal(saved.themes[0].name, "THEME 0");
  assert.equal(saved.mode, "ghostty");
});

test("Ghostty controls retain contrast for a near-threshold foreground", async () => {
  const { readFileSync } = require("node:fs");
  const { join } = require("node:path");
  const { parseGhosttyTheme } = await import("../extension/ghostty.mjs");
  const colors = parseGhosttyTheme("background = #ffffff\nforeground = #767676\n");
  assert.equal(colors.background, "#ffffff");
  assert.equal(colors.foreground, "#767676");
  const luminance = hex => hex.slice(1).match(/../g).map(value => parseInt(value, 16) / 255)
    .map(value => value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4)
    .reduce((sum, value, i) => sum + value * [0.2126, 0.7152, 0.0722][i], 0);
  const contrast = (luminance(colors.background) + 0.05) / (luminance(colors.foreground) + 0.05);
  assert.ok(contrast >= 4.5 && contrast < 4.6);

  const css = readFileSync(join(__dirname, "../cmd/whiskers-desktop/web/static/style.css"), "utf8");
  const ghostty = css.match(/:root\[data-ghostty\]\s*\{([^}]+)\}/)[1];
  for (const property of ["mantle", "surface0", "surface1"]) {
    assert.match(ghostty, new RegExp(`--ctp-${property}:\\s*var\\(--ctp-base\\)`));
  }
  assert.match(ghostty, /--ctp-base:\s*var\(--ghostty-background\)/);
  assert.match(css, /--chip-bg:\s*var\(--ctp-surface0\)/);
  assert.match(ghostty, /--accent-bg:\s*var\(--ctp-base\)/);
  assert.match(css, /:root\[data-ghostty\] \.active-filters \.filter-chip:hover\s*\{\s*background:\s*var\(--ctp-base\)/);
  const popup = readFileSync(join(__dirname, "../extension/popup.css"), "utf8");
  assert.match(popup, /:root\[data-ghostty\] :is\(button, select, textarea, input:not\(\[type="file"\]\)\)\s*\{[^}]*background:\s*var\(--ghostty-background\)/);
});
