// Suggestions never change the selected tags until the user chooses one.
export function availableSuggestions(suggestions, registered, selected) {
  const seen = new Set();
  return (suggestions ?? []).filter(item => {
    if (!item?.name || !registered.includes(item.name) || seen.has(item.name)) return false;
    seen.add(item.name);
    return true;
  }).slice(0, 5).filter(item => !selected.includes(item.name));
}

export function collectionSuggestions(classification, available, legacyNames = []) {
  const items = [...(classification?.collection_suggestions ?? []), ...legacyNames.map(name => ({ name, reason: "" }))];
  const seen = new Set();
  return items.filter(item => {
    if (!item?.name || !available.includes(item.name) || seen.has(item.name)) return false;
    seen.add(item.name);
    return true;
  });
}

export function collectionReason(select, reason, id) {
  reason.id = id;
  reason.setAttribute("role", "status");
  reason.setAttribute("aria-live", "polite");
  reason.setAttribute("aria-atomic", "true");
  select.setAttribute("aria-describedby", id);
  return (name, items, showEmpty = true) => {
    const text = items.find(item => item.name === name)?.reason;
    reason.textContent = text ? `${name}: ${text}` :
      (name && showEmpty ? `No suggestion reason for ${name}.` : "");
  };
}

export function renderTagChoices(container, suggestions, registered, selected, change, fallback, idPrefix = "tag-choice") {
  container.replaceChildren();
  container.className = "tag-choices";
  let index = 0;
  const group = (label, items, remove) => {
    if (!items.length) return;
    const section = document.createElement("section");
    const heading = document.createElement("strong");
    heading.textContent = label;
    section.append(heading);
    for (const item of items) {
      const row = document.createElement("div");
      row.className = "tag-choice-row";
      const button = document.createElement("button");
      button.type = "button";
      button.textContent = `${remove ? "Remove" : "Add"} ${item.name}`;
      button.dataset.tagName = item.name;
      button.addEventListener("click", () => {
        const before = [...container.querySelectorAll("button")];
        const pos = before.indexOf(button);
        change(item.name, !remove);
        const after = [...container.querySelectorAll("button")];
        const target = after.find(node => node.dataset.tagName === item.name) ??
          after[Math.min(pos, after.length - 1)] ?? fallback;
        target.focus();
      });
      row.append(button);
      if (item.reason) {
        const reason = document.createElement("span");
        reason.id = `${idPrefix}-reason-${++index}`;
        reason.className = "tag-choice-reason";
        reason.textContent = item.reason;
        button.setAttribute("aria-describedby", reason.id);
        row.append(reason);
      }
      section.append(row);
    }
    container.append(section);
  };
  group("Selected tags", selected.map(name => ({ name })), true);
  group("Suggested tags", availableSuggestions(suggestions, registered, selected), false);
  container.hidden = !container.childElementCount;
}
