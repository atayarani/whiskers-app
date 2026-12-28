import { Call } from "/wails/runtime.js";

// The sidebar's Git summary and Undo button.
export function initHistory(loadData) {
  const $ = id => document.getElementById(id);
  const git = $("git-status");
  const button = $("undo");
  const message = $("undo-status");
  let latest;
  let confirming = false;

  function count(n, word) {
    return `${n} ${word}${n === 1 ? "" : "s"}`;
  }

  function label() {
    const what = `${latest.label} (${count(latest.files, "file")})`;
    button.textContent = confirming ? `Confirm: undo ${what}` : `Undo ${what}`;
  }

  async function refresh() {
    confirming = false;
    try {
      const status = await Call.ByName("main.BookmarkView.GitStatus");
      git.hidden = !status.repository;
      const parts = [status.changed ? count(status.changed, "uncommitted file") : "nothing to commit"];
      if (status.ahead) parts.push(`${count(status.ahead, "commit")} to push`);
      if (status.behind) parts.push(`${count(status.behind, "commit")} to pull`);
      git.textContent = `Git: ${parts.join(" · ")}`;
    } catch (error) {
      git.hidden = false;
      git.textContent = `Git status unavailable: ${error.message}`;
    }
    try {
      const status = await Call.ByName("main.BookmarkView.UndoStatus");
      latest = status.id ? status : undefined;
    } catch {
      latest = undefined; // An older companion has no undo.
    }
    button.hidden = !latest;
    if (latest) label();
  }

  button.addEventListener("click", async () => {
    if (!latest) return;
    if (!confirming) {
      confirming = true;
      label();
      return;
    }
    button.disabled = true;
    message.textContent = "Undoing…";
    try {
      await Call.ByName("main.BookmarkView.Undo", latest.id);
      message.textContent = `Undid the ${latest.label}.`;
    } catch (error) {
      message.textContent = error.message;
    }
    button.disabled = false;
    await loadData();
  });
  button.addEventListener("blur", () => {
    if (!confirming || button.disabled) return;
    confirming = false;
    label();
  });

  return refresh;
}
