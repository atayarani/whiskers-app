import assert from "node:assert/strict";
import test from "node:test";
import { actionsFor, draftOf, initialChoice, restoreChoice, toApply, useProfile } from "./enrich-draft.mjs";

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
  assert.equal(apply.confirmed, true);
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
  const draft = draftOf(filed, { ...useProfile(filed, initialChoice(filed), true), collection: "people", confirmed: true });
  const same = restoreChoice(filed, draft);
  assert.deepEqual([same.title, same.include, same.confirmed], ["@sam", true, true]);
  const blocked = { ...filed, meta: {}, apply: { ...filed.apply, title: "Instagram post" } };
  const restored = restoreChoice(blocked, draft);
  assert.equal(restored.title, "Instagram post");
  assert.deepEqual([restored.profile, restored.include, restored.confirmed], [false, false, false]);
  const alex = { ...filed, meta: { profile_url: "https://www.instagram.com/alex/" } };
  const other = restoreChoice(alex, draft);
  assert.deepEqual([other.profile, other.include, other.confirmed, other.title], [false, false, false, "Post by Sam"]);
  const trash = draftOf(filed, { ...useProfile(filed, initialChoice(filed), true), action: "trash" });
  for (const entry of [blocked, alex]) {
    const kept = restoreChoice(entry, trash);
    assert.deepEqual([kept.profile, kept.include, kept.action], [false, true, "trash"]);
    assert.equal(toApply(entry, kept, ["instagram"]).apply.action, "trash");
  }
});

const draft = { path: "_failed/fetch/a.md", revision: "r1", action: "file", title: "Example guide (example.test)", tags: [], needs_review: true, confidence: 0.2 };
const retried = {
  action: "fail", failure_kind: "blocked", item: { revision: "r1", source_queue: "failed" },
  apply: { path: draft.path, revision: "r1", action: "fail", failure_reason: "HTTP 403" }, manual: draft,
};

test("a failed page can be recorded, filed by hand, or moved to Trash", () => {
  const start = initialChoice(retried);
  assert.equal(start.include, false);
  assert.equal(initialChoice({ ...retried, item: { source_queue: "inbox" } }).include, true);
  assert.deepEqual(actionsFor(retried), ["fail", "file", "trash"]);
  assert.equal(toApply(retried, start, []).apply.failure_reason, "HTTP 403");
  assert.match(toApply(retried, { ...start, action: "file" }, []).error, /collection/);
  const filed = toApply(retried, { ...start, action: "file", collection: "guides", confirmed: true }, []).apply;
  assert.deepEqual([filed.action, filed.title, filed.confirmed, filed.needs_review], ["file", "Example guide (example.test)", true, false]);
  assert.equal("failure_reason" in filed, false);
  assert.deepEqual(toApply(retried, { ...start, action: "trash" }, []).apply, { path: draft.path, revision: "r1", action: "trash" });
});

test("an unconfirmed manual filing stays flagged", () => {
  const choice = { ...initialChoice(retried), action: "file", collection: "guides" };
  const { apply } = toApply(retried, choice, []);
  assert.equal(apply.needs_review, true);
  assert.equal("confirmed" in apply, false);
});

test("a selection for a retry does not select the result", () => {
  const listed = { ...retried, action: "failed", apply: draft };
  const picked = draftOf(listed, { ...initialChoice(listed), include: true });
  assert.equal(restoreChoice(listed, picked).include, true);
  assert.equal(restoreChoice(retried, picked).include, false);
  assert.equal(restoreChoice({ ...listed, action: "file", manual: undefined }, picked).include, false);
  const trash = draftOf(listed, { ...initialChoice(listed), include: true, action: "trash" });
  assert.deepEqual([restoreChoice(retried, trash).include, restoreChoice(retried, trash).action], [true, "trash"]);
});

test("a confirmation keeps the tags that the user saw", () => {
  const saved = draftOf(filed, { ...initialChoice(filed), confirmed: true });
  const later = { ...filed, apply: { ...filed.apply, tags: ["instagram", "new"] } };
  assert.equal(restoreChoice(later, saved).tags, "instagram");
});

test("a draft never applies an action that the user did not choose", () => {
  const listed = { ...retried, action: "failed", apply: draft };
  const placed = draftOf(listed, { ...initialChoice(listed), include: true, title: "Mine", collection: "guides", confirmed: true });
  for (const action of ["trash", "duplicate"]) {
    const other = { action: action === "trash" ? "defer" : "duplicate", item: listed.item, apply: { path: draft.path, revision: "r1", action } };
    const choice = restoreChoice(other, placed);
    assert.deepEqual([choice.include, choice.confirmed, choice.action], [false, false, action]);
  }
  // The user chose a folder, and then "Record the failure".
  const recorded = draftOf(retried, { ...initialChoice(retried), include: true, title: "Mine", collection: "guides", confirmed: true, action: "fail" });
  const choice = restoreChoice(listed, recorded);
  assert.deepEqual([choice.include, choice.confirmed, choice.title], [false, false, "Mine"]);
});

test("nothing in the failed list is selected for the user", () => {
  for (const action of ["failed", "fail", "duplicate", "defer"]) {
    assert.equal(initialChoice({ ...retried, action }).include, false, action);
  }
  assert.equal(initialChoice({ action: "duplicate", item: { source_queue: "inbox" }, apply: { action: "duplicate" } }).include, true);
});

test("a capture that the user cleared stays cleared when its page can be read", () => {
  const listed = { ...retried, action: "failed", apply: draft };
  const loaded = { action: "file", item: listed.item, apply: { ...draft, title: "Loaded" } };
  assert.equal(initialChoice(loaded).include, true);
  for (const chosen of [{ action: "trash" }, { collection: "guides", confirmed: true }]) {
    const cleared = draftOf(listed, { ...initialChoice(listed), ...chosen, include: false });
    assert.equal(restoreChoice(loaded, cleared).include, false);
  }
  // A draft from an earlier version does not say whether the capture was selected.
  assert.equal(restoreChoice(loaded, { revision: "r1", fields: { title: "Old" } }).include, false);
});

test("an action that is not offered is never replaced by another one", () => {
  const listed = { ...retried, action: "failed", apply: draft };
  const old = { revision: "r1", fields: { include: true, action: "fail", confirmed: true, collection: "guides", tags: "" } };
  assert.equal(restoreChoice(listed, old).include, false);
  assert.match(toApply(listed, { ...initialChoice(listed), action: "fail" }, []).error, /action/);
  const duplicate = { action: "duplicate", item: listed.item, apply: { path: draft.path, revision: "r1", action: "duplicate" } };
  assert.match(toApply(duplicate, { ...initialChoice(duplicate), action: "file", collection: "guides", title: "T" }, []).error, /action/);

  // A second capture was selected for Trash. Later it is the only one, and it can be filed.
  const second = { action: "defer", item: listed.item, apply: { path: draft.path, revision: "r1", action: "trash" } };
  const only = { action: "defer", item: listed.item, apply: draft };
  const picked = draftOf(second, { ...initialChoice(second), include: true });
  assert.equal(restoreChoice(second, picked).include, true);
  assert.equal(restoreChoice(only, picked).include, false);
});
