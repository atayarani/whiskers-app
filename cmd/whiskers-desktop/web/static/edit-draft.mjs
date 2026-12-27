export function bookmarkChanges(base, draft) {
  return Object.fromEntries(Object.entries(draft).filter(([field, value]) => {
    if (field !== "tags") return value !== base[field];
    const before = new Set(base.tags);
    const after = new Set(value);
    return before.size !== after.size || value.some(tag => !before.has(tag));
  }));
}
