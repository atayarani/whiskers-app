export function reviewDecision(item, knownTags, collections, action, selectedTags, collection, confirmed) {
  if (!confirmed) throw new Error("Confirm the selected action.");
  const proposed = new Set(item.proposed_tags || []);
  const known = new Set(knownTags);
  const hasProposals = proposed.size > 0 || !!item.proposed_collection;
  const decision = {action, tags: [], collection: ""};
  if (action === "accept-tags") {
    if (item.proposed_collection) throw new Error("Resolve the proposed collection first.");
    if (!selectedTags.length || selectedTags.some(tag => !proposed.has(tag) || !known.has(tag))) {
      throw new Error("Select at least one registered proposed tag.");
    }
    decision.tags = selectedTags;
  } else if (action === "reject-proposals") {
    if (!hasProposals) throw new Error("There are no proposals to reject.");
  } else if (action === "place-collection") {
    if (!collections.includes(collection)) throw new Error("Choose an existing collection.");
    decision.collection = collection;
  } else if (action === "confirm-placement") {
    if (hasProposals) throw new Error("Resolve the proposals first.");
  } else {
    throw new Error("Choose a valid review action.");
  }
  return [item.bookmark.path, item.bookmark.revision, decision];
}
