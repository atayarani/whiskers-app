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
  const element = () => ({
    textContent: "",
    value: "",
    children: [],
    replaceChildren(...children) { this.children = children; this.value = children[0]?.value ?? ""; },
    append(child) { this.children.push(child); },
    addEventListener(type, callback) { this[type] = callback; },
    setAttribute() {},
    focus() {},
  });
  const controls = Object.fromEntries([
    "save", "token", "status", "pair", "capture-details", "detailed-save", "save-details",
    "capture-title", "capture-collection", "capture-tag", "capture-tags", "selected-tags", "add-tag",
    "capture-notes", "capture-options-status",
  ].map(id => [id, element()]));
  controls["detailed-save"].reset = () => {
    for (const field of ["title", "collection", "tag", "notes"]) controls[`capture-${field}`].value = "";
  };
  const local = {};
  const posts = [];
  let optionsRequests = 0;
  const event = { preventDefault() {} };
  runInNewContext(script, {
    document: { getElementById: id => controls[id], createElement: element },
    Option: function(text, value) { Object.assign(this, { text, value }); },
    chrome: {
      storage: { local: { get: async () => local, set: async values => Object.assign(local, values) } },
      tabs: { query: async () => [tab] },
    },
    AbortSignal,
    TextEncoder,
    fetch: async (url, request) => {
      const captureURL = `http://127.0.0.1:${port}/v1/captures`;
      assert.equal(request.headers.Authorization, `Bearer ${token}`);
      assert.equal(request.redirect, "error");
      assert.equal(request.credentials, "omit");
      if (request.method === "GET") {
        assert.equal(url, `${captureURL}/options`);
        assert.equal(request.body, undefined);
        optionsRequests++;
        return Response.json({ collections: ["guides/maps"], tags: ["atlas", "travel"] });
      }
      assert.equal(url, captureURL);
      assert.equal(request.method, "POST");
      const payload = JSON.parse(request.body);
      posts.push(payload);
      if (payload.notes) assert.equal(controls["detailed-save"].inert, true);
      if (payload.collection === "removed-collection") return new Response(null, { status: 409 });
      return Response.json({ status: posts.length === 2 ? "duplicate" : "saved" });
    },
  });
  await controls.save.click();
  assert.equal(controls.status.textContent, `Pair the ${label} companion first.`);
  assert.equal(posts.length, 0);
  controls.token.value = token;
  await controls.pair.submit({ preventDefault() {} });
  assert.equal(local.captureToken, token);
  assert.equal(controls.token.value, "");
  await controls.save.click();
  assert.equal(controls.status.textContent, "Saved to inbox.");
  await controls.save.click();
  assert.equal(controls.status.textContent, "This URL is already in the vault.");
  assert.deepEqual(posts, [tab, tab]);
  assert.equal(optionsRequests, 0);

  controls["capture-details"].open = true;
  await controls["capture-details"].toggle();
  assert.equal(optionsRequests, 1);
  assert.deepEqual(controls["capture-collection"].children.map(option => option.value), ["", "guides/maps"]);
  assert.deepEqual(controls["capture-tags"].children.map(option => option.value), ["atlas", "travel"]);
  controls["capture-title"].value = "  An edited title  ";
  controls["capture-collection"].value = "guides/maps";
  controls["capture-notes"].value = "Private note.\nSecond line.  ";
  controls["capture-tag"].value = "not-registered";
  await controls["detailed-save"].submit(event);
  assert.match(controls["capture-options-status"].textContent, /registered tag/);
  assert.equal(posts.length, 2);
  controls["capture-tag"].value = "atlas";
  controls["add-tag"].click();
  assert.deepEqual(controls["capture-tags"].children.map(option => option.value), ["travel"]);
  controls["selected-tags"].children[0].children[0].click();
  controls["capture-tag"].value = "travel";
  controls["add-tag"].click();
  controls["capture-tag"].value = "atlas";
  await controls["detailed-save"].submit(event);
  assert.deepEqual(posts[2], {
    url: tab.url, title: "An edited title", collection: "guides/maps", tags: ["travel", "atlas"], notes: "Private note.\nSecond line.  ",
  });
  assert.equal(controls["selected-tags"].hidden, true);
  assert.equal(controls["capture-notes"].value, "");
  controls["capture-notes"].value = "Unsaved detail";
  await controls.save.click();
  assert.deepEqual(posts[3], tab);
  assert.equal(controls["capture-notes"].value, "Unsaved detail");
  controls["capture-collection"].value = "removed-collection";
  await controls["detailed-save"].submit(event);
  assert.match(controls.status.textContent, /no longer available/);
  assert.equal(controls["capture-notes"].value, "Unsaved detail");
  assert.equal(controls["detailed-save"].inert, false);
}
