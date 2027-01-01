import assert from "node:assert/strict";
import test from "node:test";
import { availableSuggestions, collectionReason, collectionSuggestions, renderTagChoices } from "./filing-suggestions.mjs";
import { draftOf, initialChoice, restoreChoice, toApply } from "./enrich-draft.mjs";

test("suggestions keep rank, exclude selected and unknown tags, and stop at five", () => {
  const suggestions = ["a", "b", "c", "d", "e", "f", "a", "unknown"].map(name => ({name, reason: name}));
  assert.deepEqual(availableSuggestions(suggestions, ["a", "b", "c", "d", "e", "f"], ["a"]).map(x => x.name), ["b", "c", "d", "e"]);
  assert.deepEqual(collectionSuggestions({collection_suggestions: [{name: "b", reason: "evidence"}]}, ["a", "b"], ["a", "b"]), [{name: "b", reason: "evidence"}, {name: "a", reason: ""}]);
});

test("suggested tags require approval and saved edits survive a preview", () => {
  const entry = {action: "file", item: {revision: "r"}, classification: {tag_suggestions: [{name: "film", reason: "35mm"}]}, apply: {action: "file", path: "x", revision: "r", title: "T", tags: ["default"], collection: "photos"}};
  const choice = initialChoice(entry);
  assert.deepEqual(toApply(entry, choice, ["default", "film"]).apply.tags, ["default"]);
  choice.tags = "film";
  const restored = restoreChoice(entry, draftOf(entry, choice));
  assert.deepEqual(toApply(entry, restored, ["default", "film"]).apply.tags, ["film"]);
  choice.tags = "";
  assert.equal(restoreChoice(entry, draftOf(entry, choice)).tags, "");
});

test("tag controls keep focus on the changed tag or the nearest available control", () => {
  let focused;
  class Node {
    constructor(tag) { this.tag = tag; this.children = []; this.listeners = {}; this.dataset = {}; this.attributes = {}; }
    append(...children) { this.children.push(...children); }
    replaceChildren(...children) { this.children = children; }
    setAttribute(name, value) { this.attributes[name] = value; }
    get childElementCount() { return this.children.length; }
    addEventListener(name, handler) { this.listeners[name] = handler; }
    querySelectorAll(tag) {
      return this.children.flatMap(child => typeof child === "string" ? [] :
        [...(child.tag === tag ? [child] : []), ...child.querySelectorAll(tag)]);
    }
    focus() { focused = this; }
  }
  const previous = globalThis.document;
  globalThis.document = {createElement: tag => new Node(tag), createTextNode: text => text};
  try {
    const root = new Node("div");
    const fallback = new Node("input");
    let selected = [];
    const suggestions = [{name: "film", reason: "35mm"}, {name: "portrait", reason: "profile"}];
    const render = () => renderTagChoices(root, suggestions, ["film", "portrait"], selected, (name, add) => {
      selected = add ? [...selected, name] : selected.filter(tag => tag !== name);
      render();
    }, fallback, "test-tags");
    render();
    const firstRow = root.children[0].children[1];
    assert.equal(firstRow.children[1].textContent, "35mm");
    assert.equal(firstRow.children[0].attributes["aria-describedby"], firstRow.children[1].id);
    assert.notEqual(firstRow.children[1].id, root.children[0].children[2].children[1].id);
    root.querySelectorAll("button")[1].listeners.click();
    assert.equal(focused.textContent, "Remove portrait");
    focused.listeners.click();
    assert.equal(focused.textContent, "Add portrait");
    selected = ["manual", "other"];
    renderTagChoices(root, [], [], selected, (name) => {
      selected = selected.filter(tag => tag !== name);
      renderTagChoices(root, [], [], selected, () => {}, fallback);
    }, fallback);
    root.querySelectorAll("button")[0].listeners.click();
    assert.equal(focused.textContent, "Remove other");
    selected = ["manual"];
    renderTagChoices(root, [], [], selected, () => renderTagChoices(root, [], [], [], () => {}, fallback), fallback);
    root.querySelectorAll("button")[0].listeners.click();
    assert.equal(focused, fallback);
    assert.equal(root.hidden, true);
  } finally { globalThis.document = previous; }
});

test("collection reasons describe each select and announce changes", () => {
  const node = () => ({ attributes: {}, setAttribute(name, value) { this.attributes[name] = value; } });
  const select = node();
  const reason = node();
  const update = collectionReason(select, reason, "reason-1");
  assert.equal(select.attributes["aria-describedby"], "reason-1");
  assert.equal(reason.id, "reason-1");
  assert.equal(reason.attributes.role, "status");
  assert.equal(reason.attributes["aria-live"], "polite");
  assert.equal(reason.attributes["aria-atomic"], "true");
  update("photos", [{name: "photos", reason: "Similar profiles"}]);
  assert.equal(reason.textContent, "photos: Similar profiles");
  update("other", []);
  assert.equal(reason.textContent, "No suggestion reason for other.");
  update("", []);
  assert.equal(reason.textContent, "");
  update("other", [], false);
  assert.equal(reason.textContent, "");
  const second = node();
  const secondReason = node();
  collectionReason(second, secondReason, "reason-2");
  assert.notEqual(select.attributes["aria-describedby"], second.attributes["aria-describedby"]);
});
