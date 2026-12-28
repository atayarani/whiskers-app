// What the user chose for each capture in the enrichment preview.

export function initialChoice(entry) {
  const apply = entry.apply;
  return {
    include: !!apply && entry.action !== "defer",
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
  // A confirmation is for the folder that the user saw, even if it was the suggestion then.
  if (choice.confirmed) fields.collection = choice.collection;
  if (!Object.keys(fields).length) return undefined;
  const draft = { revision: entry.item.revision, fields };
  if (choice.profile) draft.profileURL = entry.meta?.profile_url;
  return draft;
}

// A draft made for an older version of a capture is ignored.
export function restoreChoice(entry, draft) {
  const base = initialChoice(entry);
  if (draft?.revision !== entry.item.revision) return base;
  const fields = { ...draft.fields };
  // Profile text must not stay when this preview offers no profile, or another one.
  if (fields.profile && draft.profileURL !== entry.meta?.profile_url) {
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
  if (entry.apply.action !== "file") return { apply: entry.apply };
  if (!choice.collection) return { error: "Choose a collection." };
  const title = choice.title.trim();
  if (!title) return { error: "Enter a title." };
  const tags = [...new Set(choice.tags.split(",").map(tag => tag.trim()).filter(Boolean))];
  const unknown = tags.filter(tag => !registeredTags.includes(tag));
  if (unknown.length) return { error: `Not a registered tag: ${unknown.join(", ")}. Add it in Manage tags first.` };
  const apply = { ...entry.apply, title, description: choice.description.trim(), tags, collection: choice.collection };
  if (choice.profile && entry.meta?.profile_url) apply.url = entry.meta.profile_url;
  // Only the user's confirmation removes a review flag. A different, unconfirmed folder adds one.
  apply.needs_review = !choice.confirmed && (!!entry.apply.needs_review || choice.collection !== entry.apply.collection);
  if (choice.confirmed) delete apply.confidence;
  return { apply };
}
