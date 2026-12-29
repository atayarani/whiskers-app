const assert = require("node:assert/strict");
const { execFileSync } = require("node:child_process");
const { createHash, webcrypto } = require("node:crypto");
const { chmodSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, realpathSync, rmSync, statSync, writeFileSync } = require("node:fs");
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
  const builtHTML = readFileSync(join(output, "popup.html"), "utf8");
  const builtJS = readFileSync(join(output, "popup.js"), "utf8");
  assert.doesNotMatch(builtHTML, /9877|test companion/i);
  assert.doesNotMatch(builtJS, /9877|test companion/i);
  await checkPopup(builtJS, 9876, "Go");
});

test("capture setup stages a private LaunchAgent without loading it", { skip: process.platform !== "darwin" }, (t) => {
  const tmp = realpathSync(mkdtempSync(join(tmpdir(), "whiskers-capture-test-")));
  t.after(() => rmSync(tmp, { recursive: true, force: true }));
  const data = join(tmp, "test vault");
  mkdirSync(data);
  mkdirSync(join(data, "_inbox"));
  writeFileSync(join(data, "AGENTS.md"), "");
  writeFileSync(join(tmp, "go"), '#!/bin/sh\ntest "$GOWORK $1 $2" = "off build -o" && touch "$3"\n', { mode: 0o700 });
  writeFileSync(join(tmp, "launchctl"), '#!/bin/sh\ntouch "$HOME/loaded"\n', { mode: 0o700 });
  const run = () => execFileSync("bash", [require.resolve("../scripts/setup-capture.sh"), data], {
    cwd: tmp, encoding: "utf8", stdio: "pipe",
    env: { ...process.env, HOME: tmp, PATH: `${tmp}:${process.env.PATH}` },
  });

  // Another companion on the same port stops the setup before it changes anything.
  const agents = join(tmp, "Library/LaunchAgents");
  mkdirSync(agents, { recursive: true });
  const other = join(agents, "local.other.plist");
  const useOther = args => writeFileSync(other, JSON.stringify({ Label: "local.other", ProgramArguments: args }));
  for (const port of [["-port", "9876"], ["-port=9876"]]) {
    useOther(["/opt/whiskers-companion", ...port]);
    assert.throws(run, error => error.stderr.includes(`already uses port 9876: ${other}`));
  }
  assert.throws(() => statSync(join(tmp, ".local")), { code: "ENOENT" });
  useOther(["/opt/whiskers-companion", "-port", "9877"]);

  const output = run();
  const state = join(tmp, ".local/state/whiskers");
  const tokenFile = join(state, "capture-token");
  const saved = readFileSync(tokenFile, "utf8");
  assert.match(saved, /^[0-9a-f]{64}\n$/);
  assert.ok(!output.includes(saved.trim()));
  assert.equal(statSync(state).mode & 0o777, 0o700);
  assert.equal(statSync(tokenFile).mode & 0o777, 0o600);
  const plist = join(tmp, "Library/LaunchAgents/local.whiskers-companion.plist");
  const readAgent = () => JSON.parse(execFileSync("plutil", ["-convert", "json", "-o", "-", plist], { encoding: "utf8" }));
  const agent = readAgent();
  assert.deepEqual(agent.ProgramArguments, [join(state, "whiskers-companion"), "-live-vault", data, "-port", "9876", "-capture-token-file", tokenFile]);
  assert.equal(agent.EnvironmentVariables.WHISKERS_CAPTURE_ORIGIN, "chrome-extension://gbojakjodplhoeahhcjmgiedebppfegn");
  assert.equal(agent.RunAtLoad, true);
  assert.equal(agent.KeepAlive, true);
  assert.equal(statSync(plist).mode & 0o777, 0o600);
  assert.throws(() => statSync(join(tmp, "loaded")), { code: "ENOENT" });
  assert.equal(readdirSync(join(tmp, ".local/share/whiskers/extension")).length, 7);
  execFileSync("plutil", ["-replace", "KeepAlive", "-bool", "NO", plist]);
  assert.match(run(), /Keeping existing LaunchAgent settings/);
  assert.equal(readAgent().KeepAlive, false);
  assert.equal(readFileSync(tokenFile, "utf8"), saved);

  chmodSync(state, 0o755);
  assert.throws(run, /Expected a private directory/);
  assert.equal(readFileSync(tokenFile, "utf8"), saved);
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
    "save", "token", "status", "url-status", "open-bookmark", "settings", "pairing-status", "companion-status",
    "check-companion", "clear-token", "pair", "capture-details", "detailed-save", "save-details",
    "capture-title", "capture-collection", "capture-tag", "capture-tags", "selected-tags", "add-tag",
    "capture-notes", "capture-options-status",
  ].map(id => [id, element()]));
  controls["detailed-save"].reset = () => {
    for (const field of ["title", "collection", "tag", "notes"]) controls[`capture-${field}`].value = "";
  };
  const local = {};
  const posts = [];
  let optionsRequests = 0;
  let checks = 0;
  let delayCheck;
  const event = { preventDefault() {} };
  runInNewContext(script, {
    document: { getElementById: id => controls[id], createElement: element },
    Option: function(text, value) { Object.assign(this, { text, value }); },
    chrome: {
      storage: {
        local: {
          get: async () => local,
          set: async values => Object.assign(local, values),
          remove: async key => { delete local[key]; },
        },
      },
      tabs: { query: async () => [tab] },
    },
    AbortSignal,
    TextEncoder,
    crypto: webcrypto,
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
      if (url === `${captureURL}/check`) {
        assert.equal(request.method, "POST");
        assert.deepEqual(JSON.parse(request.body), { url: tab.url });
        checks++;
        if (delayCheck) await new Promise(resolve => delayCheck(resolve));
        return Response.json({ duplicate: false });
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
  assert.equal(controls["url-status"].textContent, `Pair the ${label} companion to check this page.`);
  assert.equal(controls["pairing-status"].textContent, "Pairing: Not paired.");
  assert.equal(controls["companion-status"].textContent, `Companion: Pair the ${label} companion on 127.0.0.1:${port} to check status.`);
  assert.equal(controls["clear-token"].hidden, true);
  assert.equal(posts.length, 0);
  assert.equal(checks, 0);
  controls.token.value = token;
  await controls.pair.submit({ preventDefault() {} });
  assert.equal(local.captureToken, token);
  assert.equal(controls.token.value, "");
  assert.equal(controls["pairing-status"].textContent, "Pairing: Paired in this browser profile.");
  assert.equal(controls["clear-token"].hidden, false);
  assert.equal(checks, 1);
  assert.equal(controls["url-status"].textContent, "Not in the vault.");
  const started = new Promise(resolve => { delayCheck = resolve; });
  controls.token.value = token;
  const pairAgain = controls.pair.submit(event);
  const finishCheck = await started;
  assert.equal(controls["url-status"].textContent, "Checking this page…");
  await controls.save.click();
  assert.equal(controls.status.textContent, "Saved to inbox.");
  assert.equal(controls["url-status"].textContent, "Already in the vault.");
  assert.equal(controls["open-bookmark"].hidden, false);
  finishCheck();
  await pairAgain;
  delayCheck = null;
  assert.equal(controls["url-status"].textContent, "Already in the vault.");
  await controls.save.click();
  assert.equal(controls.status.textContent, "This URL is already in the vault.");
  assert.deepEqual(posts, [tab, tab]);
  assert.equal(checks, 2);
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

  controls.settings.open = true;
  await controls.settings.toggle();
  assert.equal(optionsRequests, 2);
  assert.equal(controls["companion-status"].textContent, `Companion: Connected to the ${label} companion on 127.0.0.1:${port}.`);
  await controls["check-companion"].click();
  assert.equal(optionsRequests, 4);
  assert.equal(checks, 3);
  await controls["clear-token"].click();
  assert.equal(local.captureToken, undefined);
  assert.equal(controls["clear-token"].hidden, true);
  assert.equal(controls["pairing-status"].textContent, "Pairing: Not paired.");
  assert.equal(controls["companion-status"].textContent, `Companion: Pair the ${label} companion on 127.0.0.1:${port} to check status.`);
  assert.equal(controls["url-status"].textContent, `Pair the ${label} companion to check this page.`);
  assert.equal(controls.status.textContent, "Token removed from this browser profile.");
  assert.equal(controls["open-bookmark"].hidden, true);
  assert.equal(controls["capture-collection"].disabled, true);

  await checkInitialStatus(script, port, label);
}

async function checkInitialStatus(script, port, label) {
  const openPopup = async ({ currentTab = tab, stored = { captureToken: token }, fetchImpl }) => {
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
      "save", "token", "status", "url-status", "open-bookmark", "settings", "pairing-status", "companion-status",
      "check-companion", "clear-token", "pair", "capture-details", "detailed-save", "save-details",
      "capture-title", "capture-collection", "capture-tag", "capture-tags", "selected-tags", "add-tag",
      "capture-notes", "capture-options-status",
    ].map(id => [id, element()]));
    let requests = 0;
    runInNewContext(script, {
      document: { getElementById: id => controls[id], createElement: element },
      Option: function(text, value) { Object.assign(this, { text, value }); },
      chrome: {
        storage: { local: { get: async () => stored, set: async () => {}, remove: async () => {} } },
        tabs: { query: async () => [currentTab] },
      },
      AbortSignal,
      TextEncoder,
      crypto: webcrypto,
      fetch: async (url, request) => {
        requests++;
        return fetchImpl(url, request);
      },
    });
    await new Promise(resolve => setImmediate(resolve));
    return { controls, requests: () => requests };
  };

  const existing = await openPopup({
    fetchImpl: async (url) => {
      if (url.endsWith("/options")) return Response.json({ collections: [], tags: [] });
      assert.equal(url, `http://127.0.0.1:${port}/v1/captures/check`);
      return Response.json({ duplicate: true });
    },
  });
  assert.equal(existing.requests(), 1);
  await existing.controls["check-companion"].click();
  assert.equal(existing.controls["url-status"].textContent, "Already in the vault.");
  const scheme = port === 9877 ? "whiskers-test" : "whiskers";
  const digest = createHash("sha256").update(tab.url).digest("hex");
  assert.equal(existing.controls["open-bookmark"].hidden, false);
  assert.equal(existing.controls["open-bookmark"].href, `${scheme}://bookmark/${digest}`);

  const rejected = await openPopup({ fetchImpl: async () => new Response(null, { status: 401 }) });
  assert.equal(rejected.controls["url-status"].textContent, `The ${label} companion rejected the token.`);
  rejected.controls.settings.open = true;
  await rejected.controls.settings.toggle();
  assert.equal(rejected.controls["companion-status"].textContent, `Companion: The ${label} companion on 127.0.0.1:${port} rejected the token.`);

  const badOrigin = await openPopup({ fetchImpl: async () => new Response(null, { status: 403 }) });
  assert.equal(badOrigin.controls["url-status"].textContent, `The ${label} companion rejected this extension origin.`);
  badOrigin.controls.settings.open = true;
  await badOrigin.controls.settings.toggle();
  assert.equal(badOrigin.controls["companion-status"].textContent, `Companion: The ${label} companion on 127.0.0.1:${port} rejected this extension origin.`);

  const offline = await openPopup({ fetchImpl: async () => { throw new TypeError("offline"); } });
  assert.equal(offline.controls["url-status"].textContent, "Could not check whether this URL is saved.");
  assert.equal(offline.controls["open-bookmark"].hidden, true);
  offline.controls.settings.open = true;
  await offline.controls.settings.toggle();
  assert.equal(offline.controls["companion-status"].textContent, `Companion: No response from the ${label} companion on 127.0.0.1:${port}.`);
  await offline.controls.save.click();
  assert.equal(offline.controls.status.textContent, `No response from the ${label} companion on port ${port}.`);
  assert.equal(offline.requests(), 3);

  const nonHTTP = await openPopup({
    currentTab: { url: "chrome://extensions", title: "Extensions" },
    fetchImpl: async () => { throw new Error("unexpected fetch"); },
  });
  assert.equal(nonHTTP.controls["url-status"].textContent, "Switch to an HTTP or HTTPS page to check it.");
  assert.equal(nonHTTP.requests(), 0);
}
