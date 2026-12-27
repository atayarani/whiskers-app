const { createPublicKey } = require("node:crypto");
const { mkdirSync, readFileSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");

if (process.argv.length !== 3) {
  console.error("Usage: node scripts/build-live-extension.cjs <new-output-directory>");
  process.exit(1);
}

const source = join(__dirname, "..", "extension");
const read = (file) => readFileSync(join(source, file), "utf8");
const name = "Whiskers Bookmarks (Go)";
const manifest = JSON.parse(read("manifest.json"));
manifest.name = name;
manifest.description = "Save the current page to the Whiskers inbox through the Go companion.";
manifest.action.default_title = name;
// This public key fixes the unpacked ID regardless of the build directory.
const publicKey = createPublicKey(`-----BEGIN PUBLIC KEY-----
MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAtXhKpv8Hb+Sw3y8f2Xbl
QaOG+k1fWqSqjmlRtH/dqyAIzmzlGFswyEDA02cE9+NbZPiHAxzHbNzduz0ZFck1
xxSVmn7SOwbSl+6HbbYpTtl+PZqnCY3RLEiMEhgzJt6sqcln9Dl7BFic4iy/UO0s
J40ykPe/TUeVvnvVhZQUfc5z5+aY70QWRuP7zud6YKkCwOHy/5NVSD0pl6AOhPLS
Rp9AUs8O5Wj5Q+MLyX49Q3y88BXk4JQe6IoXJIUurJhBhRWvaE9g3IcOuut6uvKT
vuD1KfD6hH4eTuUlj/h9YNSteHC+SQc+p/gqUee94sKt/bNF2Xb2faX4JxxXeQse
lwIDAQAB
-----END PUBLIC KEY-----`);
manifest.key = publicKey.export({ type: "spki", format: "der" }).toString("base64");

const output = process.argv[2];
const files = {
  "manifest.json": JSON.stringify(manifest, null, 2) + "\n",
  "popup.html": read("popup.html").replaceAll("Whiskers Bookmarks (Test)", name).replaceAll("test companion", "Go companion"),
  "popup.js": read("popup.js").replaceAll("9877", "9876").replaceAll("test companion", "Go companion").replaceAll("whiskers-test://", "whiskers://"),
  "popup.css": read("popup.css"),
  "ghostty.mjs": read("ghostty.mjs"),
  "palette.mjs": read("palette.mjs"),
  "LICENSE": readFileSync(join(source, "..", "LICENSE"), "utf8"),
};
mkdirSync(output);
for (const [file, text] of Object.entries(files)) writeFileSync(join(output, file), text, { flag: "wx" });
