import assert from "node:assert/strict";
import test from "node:test";
import { draftOf, initialChoice, restoreChoice, toApply, useProfile } from "./enrich-draft.mjs";

const filed = {
  action: "file",
  item: { revision: "r1" },
  meta: { profile_url: "https://www.instagram.com/sam/" },
  apply: { action: "file", title: "Post by Sam", description: "Caption", tags: ["instagram"], collection: "social", needs_review: true, confidence: 0.3 },
};
const deferred = { action: "defer", item: { revision: "r1" }, apply: { action: "file", title: "T", tags: [], needs_review: true, confidence: 0 } };

test("an untouched suggestion stays flagged and saves no draft", () => {
  const choice = initialChoice(filed);
  assert.equal(choice.include, true);
  assert.equal(draftOf(filed, choice), undefined);
  assert.equal(toApply(filed, choice, ["instagram"]).apply.needs_review, true);
});

test("a deferred capture is skipped until the user places and confirms it", () => {
  assert.equal(initialChoice(deferred).include, false);
  assert.match(toApply(deferred, initialChoice(deferred), []).error, /collection/);
  const choice = { ...initialChoice(deferred), include: true, collection: "guides", confirmed: true };
  const { apply } = toApply(deferred, choice, []);
  assert.equal(apply.needs_review, false);
  assert.equal("confidence" in apply, false);
});

test("edits apply, unregistered tags do not, and another folder stays flagged", () => {
  const sure = { ...filed, apply: { ...filed.apply, needs_review: false } };
  const choice = { ...initialChoice(sure), title: " New ", tags: "instagram, instagram", collection: "people" };
  assert.deepEqual(toApply(sure, choice, ["instagram"]).apply.tags, ["instagram"]);
  assert.equal(toApply(sure, choice, ["instagram"]).apply.title, "New");
  assert.equal(toApply(sure, choice, ["instagram"]).apply.needs_review, true);
  assert.match(toApply(sure, { ...choice, tags: "nope" }, ["instagram"]).error, /nope/);
});

test("the profile address applies only when chosen", () => {
  assert.equal("url" in toApply(filed, initialChoice(filed), ["instagram"]).apply, false);
  const choice = useProfile(filed, initialChoice(filed), true);
  assert.equal(choice.title, "@sam");
  assert.equal(toApply(filed, choice, ["instagram"]).apply.url, "https://www.instagram.com/sam/");
  assert.equal(useProfile(filed, choice, false).title, "Post by Sam");
});

test("a draft survives a new preview only for the same capture version", () => {
  const choice = { ...initialChoice(filed), include: false, title: "Mine" };
  const draft = JSON.parse(JSON.stringify(draftOf(filed, choice)));
  assert.deepEqual(restoreChoice(filed, draft), choice);
  assert.deepEqual(restoreChoice({ ...filed, item: { revision: "r2" } }, draft), initialChoice(filed));
});

test("a confirmation stays with the folder that the user saw", () => {
  const draft = draftOf(filed, { ...initialChoice(filed), confirmed: true });
  const moved = { ...filed, apply: { ...filed.apply, collection: "elsewhere" } };
  assert.equal(toApply(moved, restoreChoice(moved, draft), ["instagram"]).apply.collection, "social");
});

test("profile text is dropped when the profile is no longer offered", () => {
  const draft = draftOf(filed, useProfile(filed, initialChoice(filed), true));
  assert.equal(restoreChoice(filed, draft).title, "@sam");
  const blocked = { ...filed, meta: {}, apply: { ...filed.apply, title: "Instagram post" } };
  const restored = restoreChoice(blocked, draft);
  assert.equal(restored.title, "Instagram post");
  assert.equal(restored.profile, false);
});
