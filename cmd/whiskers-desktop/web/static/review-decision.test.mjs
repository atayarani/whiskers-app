import assert from "node:assert/strict";
import { reviewDecision } from "./review-decision.mjs";

const item = {bookmark: {path: "guides/a.md", revision: "rev"}, proposed_tags: ["known", "unknown"], proposed_collection: null};
const decide = (entry, action, tags = [], collection = "", confirmed = true) =>
  reviewDecision(entry, ["known"], ["guides", "other"], action, tags, collection, confirmed);
assert.deepEqual(decide(item, "accept-tags", ["known"]), ["guides/a.md", "rev", {action: "accept-tags", tags: ["known"], collection: ""}]);
assert.deepEqual(decide(item, "reject-proposals"), ["guides/a.md", "rev", {action: "reject-proposals", tags: [], collection: ""}]);
assert.deepEqual(decide(item, "place-collection", [], "other"), ["guides/a.md", "rev", {action: "place-collection", tags: [], collection: "other"}]);
assert.deepEqual(decide({...item, proposed_tags: []}, "confirm-placement"), ["guides/a.md", "rev", {action: "confirm-placement", tags: [], collection: ""}]);
assert.throws(() => decide(item, "accept-tags", ["unknown"]));
assert.throws(() => decide(item, "accept-tags"));
assert.throws(() => decide({...item, proposed_collection: {name: "other"}}, "accept-tags", ["known"]));
assert.throws(() => decide(item, "confirm-placement"));
assert.throws(() => decide(item, "place-collection", [], "missing"));
assert.throws(() => decide(item, "reject-proposals", [], "", false));
