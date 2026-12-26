const assert = require("node:assert/strict");
const { execFileSync } = require("node:child_process");
const { createHash } = require("node:crypto");
const { mkdtempSync, readdirSync, readFileSync, rmSync } = require("node:fs");
const { tmpdir } = require("node:os");
const { join } = require("node:path");
const { test } = require("node:test");
const { runInNewContext } = require("node:vm");

const tab = { url: "https://test.example/page?keep=1#part", title: "Test page" };
const token = "ab".repeat(32);

test("test extension pairs and reports save and duplicate", async () => {
  await checkPopup(readFileSync(require.resolve("../extension/popup.js"), "utf8"), 9877, "test");
});

test("Go extension builds with a stable ID and uses port 9876", async (t) => {
  const tmp = mkdtempSync(join(tmpdir(), "whiskers-extension-test-"));
  t.after(() => rmSync(tmp, { recursive: true, force: true }));
  const output = join(tmp, "addon");
  const build = require.resolve("../scripts/build-live-extension.cjs");
  execFileSync(process.execPath, [build, output]);
  assert.throws(() => execFileSync(process.execPath, [build, output], { stdio: "pipe" }), /EEXIST/);
  assert.deepEqual(readdirSync(output).sort(), ["LICENSE", "ghostty.mjs", "manifest.json", "palette.mjs", "popup.css", "popup.html", "popup.js"]);
  const { parseGhosttyTheme } = await import(join(output, "ghostty.mjs"));
  assert.equal(parseGhosttyTheme("background=111111\nforeground=222222").foreground, "#ffffff");
  assert.equal(readFileSync(join(output, "LICENSE"), "utf8"), readFileSync(join(__dirname, "..", "LICENSE"), "utf8"));
  const manifest = JSON.parse(readFileSync(join(output, "manifest.json"), "utf8"));
  const id = createHash("sha256").update(Buffer.from(manifest.key, "base64")).digest("hex").slice(0, 32)
    .replace(/./g, c => "abcdefghijklmnop"[parseInt(c, 16)]);
  assert.equal(id, "gbojakjodplhoeahhcjmgiedebppfegn");
  assert.equal(manifest.name, "Whiskers Bookmarks (Go)");
  await checkPopup(readFileSync(join(output, "popup.js"), "utf8"), 9876, "Go");
});

async function checkPopup(script, port, label) {
  const controls = Object.fromEntries(["save", "token", "status", "pair"].map(id => [id, {
    textContent: "",
    addEventListener(type, callback) { this[type] = callback; },
  }]));
  const local = {};
  const outcomes = ["saved", "duplicate"];
  let requests = 0;
  runInNewContext(script, {
    document: { getElementById: id => controls[id] },
    chrome: {
      storage: { local: { get: async () => local, set: async values => Object.assign(local, values) } },
      tabs: { query: async () => [tab] },
    },
    AbortSignal,
    fetch: async (url, request) => {
      requests++;
      assert.equal(url, `http://127.0.0.1:${port}/v1/captures`);
      assert.equal(request.method, "POST");
      assert.equal(request.headers.Authorization, `Bearer ${token}`);
      assert.equal(request.redirect, "error");
      assert.equal(request.credentials, "omit");
      assert.deepEqual(JSON.parse(request.body), tab);
      return new Response(JSON.stringify({ status: outcomes.shift() }));
    },
  });
  await controls.save.click();
  assert.equal(controls.status.textContent, `Pair the ${label} companion first.`);
  assert.equal(requests, 0);
  controls.token.value = token;
  await controls.pair.submit({ preventDefault() {} });
  assert.equal(local.captureToken, token);
  assert.equal(controls.token.value, "");
  await controls.save.click();
  assert.equal(controls.status.textContent, "Saved to inbox.");
  await controls.save.click();
  assert.equal(controls.status.textContent, "This URL is already in the vault.");
  assert.equal(requests, 2);
}
