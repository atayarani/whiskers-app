const assert = require("node:assert/strict");
const { test } = require("node:test");

const themeFile = `# Ghostty theme
background = 101020
foreground = #f1f1f1
palette = 4=#99ccff
selection-background = cell-foreground
selection-foreground = cell-background
config-file = /not-read
`;

test("Ghostty import persists across opens and does not replace a theme on invalid input", async () => {
  const { parseGhosttyTheme, setupGhostty } = await import("../extension/ghostty.mjs");
  const light = parseGhosttyTheme("background = #fbfbfb\r\nforeground = #fefefe\r\n");
  assert.equal(light.foreground, "#000000");

  const saved = new Map();
  const storage = { get: key => saved.get(key), set: (key, value) => saved.set(key, value), remove: key => saved.delete(key) };
  async function open() {
    const handlers = {};
    const controls = new Map(["file", "import", "reset", "status"].map(name => [`ghostty-${name}`, {
      addEventListener(event, handler) { handlers[name] = handler; },
    }]));
    const colors = new Map();
    const root = { dataset: {}, style: { setProperty: (key, value) => colors.set(key, value), removeProperty: key => colors.delete(key) } };
    await setupGhostty({ getElementById: id => controls.get(id), documentElement: root }, storage);
    return { handlers, controls, colors, root };
  }
  async function importFile(view, text, size = text.length) {
    view.controls.get("ghostty-file").files = [{ name: "Test palette", size, text: async () => text }];
    await view.handlers.file();
  }
  const first = await open();
  await importFile(first, themeFile);
  assert.equal(first.root.dataset.ghostty, "dark");
  assert.equal(first.colors.get("--ghostty-accent"), "#99ccff");
  assert.equal(first.colors.get("--ghostty-warning"), "#f1f1f1");
  assert.equal(first.colors.get("--ghostty-danger"), "#f1f1f1");
  assert.equal(first.colors.get("--ghostty-selection-fg"), "#101020");
  await importFile(first, "background = url(https://example.test)");
  assert.match(first.controls.get("ghostty-status").textContent, /hexadecimal/);
  await importFile(first, themeFile, 128 * 1024 + 1);
  assert.match(first.controls.get("ghostty-status").textContent, /128 KiB/);
  const reopened = await open();
  assert.deepEqual(reopened.colors, first.colors);
  await reopened.handlers.reset();
  assert.equal(reopened.colors.size, 0);
  assert.equal(reopened.root.dataset.ghostty, undefined);
  assert.equal(saved.size, 0);
});
