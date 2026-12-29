// What the user chose for each capture in the enrichment preview.

export const failureLabels = {
  gone: "Page removed",
  domain: "Site no longer exists",
  blocked: "Site blocks automated requests",
  "sign-in": "Needs sign-in",
  private: "Private network address",
  filtered: "Blocked by a DNS filter",
  temporary: "Temporary problem",
  other: "Other problem",
};

// The actions that the user can choose for a capture, with the suggested one first.
export function actionsFor(entry) {
  if (!entry.apply) return [];
  const actions = [entry.apply.action];
  if (entry.manual) actions.push("file");
  return [...new Set([...actions, "trash"])];
}

export function initialChoice(entry) {
  const apply = entry.manual ?? entry.apply;
  // Nothing in _failed changes until the user selects it, except a page that can be read again.
  const waits = entry.action === "defer" || entry.item.source_queue === "failed" && entry.action !== "file";
  return {
    include: !!entry.apply && !waits,
    action: entry.apply?.action ?? "",
    title: apply?.title ?? "",
    description: apply?.description ?? "",
    tags: (apply?.tags ?? []).join(", "),
    collection: apply?.collection ?? "",
    confirmed: false,
    profile: false,
  };
}

// Save only what the user changed, so that a later preview can still improve the rest.
export function draftOf(entry, choice) {
  const base = initialChoice(entry);
  const fields = Object.fromEntries(Object.entries(choice).filter(([key, value]) => value !== base[key]));
  // A confirmation is for the folder and tags that the user saw, even if they were the suggestion then.
  if (choice.confirmed) Object.assign(fields, { action: choice.action, collection: choice.collection, tags: choice.tags });
  if (!Object.keys(fields).length) return undefined;
  // The default selection can differ in a later preview, so always save what the user left.
  fields.include = choice.include;
  const draft = { revision: entry.item.revision, seen: entry.action, action: choice.action, fields };
  if (choice.profile) draft.profileURL = entry.meta?.profile_url;
  return draft;
}

// A draft made for an older version of a capture is ignored.
export function restoreChoice(entry, draft) {
  const base = initialChoice(entry);
  if (draft?.revision !== entry.item.revision) return base;
  const fields = { include: false, ...draft.fields };
  if (!actionsFor(entry).includes(draft.action ?? fields.action ?? "file")) {
    // The user chose an action that this result does not offer. Keep the text, but select nothing.
    delete fields.action;
    delete fields.confirmed;
    fields.include = false;
  } else if (fields.include && !fields.action && (draft.seen !== entry.action || draft.action !== base.action)) {
    // A selection is for the result that the user saw. Selecting a capture to retry it must not also
    // select the outcome of the retry.
    fields.include = false;
  }
  // Profile text must not stay when this preview offers no profile, or another one. The user confirmed
  // the profile, not the post. Moving the capture to Trash does not depend on the profile.
  if (fields.profile && draft.profileURL !== entry.meta?.profile_url) {
    if ((fields.action ?? base.action) === "file") fields.include = false;
    delete fields.confirmed;
    delete fields.profile;
    delete fields.title;
    delete fields.description;
  }
  return { ...base, ...fields };
}

export function useProfile(entry, choice, on) {
  const base = initialChoice(entry);
  if (!on) return { ...choice, profile: false, title: base.title, description: base.description };
  const handle = new URL(entry.meta.profile_url).pathname.replaceAll("/", "");
  return { ...choice, profile: true, title: `@${handle}`, description: `Instagram profile of @${handle}.` };
}

export function toApply(entry, choice, registeredTags) {
  if (!entry.apply) return { error: "This capture cannot be applied." };
  const { path, revision } = entry.apply;
  if (choice.action === "trash") return { apply: { path, revision, action: "trash" } };
  if (choice.action !== "file") {
    return choice.action === entry.apply.action ? { apply: entry.apply } : { error: "Choose an action." };
  }
  const base = entry.manual ?? entry.apply;
  if (base.action !== "file") return { error: "Choose an action." };
  if (!choice.collection) return { error: "Choose a collection." };
  const title = choice.title.trim();
  if (!title) return { error: "Enter a title." };
  const tags = [...new Set(choice.tags.split(",").map(tag => tag.trim()).filter(Boolean))];
  const unknown = tags.filter(tag => !registeredTags.includes(tag));
  if (unknown.length) return { error: `Not a registered tag: ${unknown.join(", ")}. Add it in Manage tags first.` };
  const apply = { ...base, title, description: choice.description.trim(), tags, collection: choice.collection };
  if (choice.profile && entry.meta?.profile_url) apply.url = entry.meta.profile_url;
  // Only the user's confirmation removes a review flag. A different, unconfirmed folder adds one.
  apply.needs_review = !choice.confirmed && (!!base.needs_review || choice.collection !== base.collection);
  if (choice.confirmed) {
    apply.confirmed = true;
    delete apply.confidence;
  }
  return { apply };
}
