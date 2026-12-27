const COMPANION_ADDRESS = "127.0.0.1:9877";
const CAPTURE_URL = `http://${COMPANION_ADDRESS}/v1/captures`;
const saveButton = document.getElementById("save");
const tokenInput = document.getElementById("token");
const statusMessage = document.getElementById("status");
const urlStatus = document.getElementById("url-status");
const openBookmark = document.getElementById("open-bookmark");
const settingsDetails = document.getElementById("settings");
const pairingStatus = document.getElementById("pairing-status");
const companionStatus = document.getElementById("companion-status");
const checkCompanionButton = document.getElementById("check-companion");
const clearTokenButton = document.getElementById("clear-token");
const captureDetails = document.getElementById("capture-details");
const detailsForm = document.getElementById("detailed-save");
const saveDetails = document.getElementById("save-details");
const titleInput = document.getElementById("capture-title");
const collectionInput = document.getElementById("capture-collection");
const tagInput = document.getElementById("capture-tag");
const tagOptions = document.getElementById("capture-tags");
const selectedList = document.getElementById("selected-tags");
const addTagButton = document.getElementById("add-tag");
const notesInput = document.getElementById("capture-notes");
const optionsStatus = document.getElementById("capture-options-status");
const selectedTags = new Set();
let availableTags = [];
let optionsRequest = 0;
let checkRequest = 0;
let companionRequest = 0;

function captureFetch(url, token, body) {
  return fetch(url, {
    method: body === undefined ? "GET" : "POST",
    headers: body === undefined ? { Authorization: `Bearer ${token}` }
      : { Authorization: `Bearer ${token}`, "Content-Type": "application/json" },
    body,
    redirect: "error",
    credentials: "omit",
    signal: AbortSignal.timeout(8_000),
  }).catch(() => null);
}

function renderPairingState(paired) {
  pairingStatus.textContent = paired ? "Pairing: Paired in this browser profile." : "Pairing: Not paired.";
  clearTokenButton.hidden = !paired;
  if (!paired) {
    companionStatus.textContent = `Companion: Pair the test companion on ${COMPANION_ADDRESS} to check status.`;
  }
}

async function loadPairingState() {
  try {
    const { captureToken } = await chrome.storage.local.get("captureToken");
    const paired = Boolean(captureToken);
    renderPairingState(paired);
    if (paired && !companionStatus.textContent) {
      companionStatus.textContent = `Companion: Ready to check the test companion on ${COMPANION_ADDRESS}.`;
    }
  } catch {
    pairingStatus.textContent = "Pairing: Could not read saved settings.";
  }
}

async function refreshCompanionStatus() {
  const request = ++companionRequest;
  let message = `Companion: Could not check the test companion on ${COMPANION_ADDRESS}.`;
  try {
    const { captureToken } = await chrome.storage.local.get("captureToken");
    const paired = Boolean(captureToken);
    if (request !== companionRequest) return;
    renderPairingState(paired);
    if (!paired) return;
    companionStatus.textContent = `Companion: Checking the test companion on ${COMPANION_ADDRESS}…`;
    const response = await captureFetch(`${CAPTURE_URL}/options`, captureToken);
    if (request !== companionRequest) return;
    if (!response) {
      message = `Companion: No response from the test companion on ${COMPANION_ADDRESS}.`;
    } else if (response.status === 401) {
      message = `Companion: The test companion on ${COMPANION_ADDRESS} rejected the token.`;
    } else if (response.status === 403) {
      message = `Companion: The test companion on ${COMPANION_ADDRESS} rejected this extension origin.`;
    } else if (response.ok) {
      message = `Companion: Connected to the test companion on ${COMPANION_ADDRESS}.`;
    } else {
      message = `Companion: The test companion returned HTTP ${response.status}.`;
    }
  } catch {
    if (request !== companionRequest) return;
  }
  if (request === companionRequest) companionStatus.textContent = message;
}

async function bookmarkLink(url) {
  const bytes = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(url));
  const hex = Array.from(new Uint8Array(bytes), byte => byte.toString(16).padStart(2, "0")).join("");
  return `whiskers-test://bookmark/${hex}`;
}

function showBookmarkLink(href) {
  openBookmark.href = href;
  openBookmark.hidden = !href;
}

async function refreshURLStatus() {
  const request = ++checkRequest;
  showBookmarkLink("");
  urlStatus.textContent = "Checking this page…";
  let href = "";
  let message = "Could not check whether this URL is saved.";
  try {
    const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
    if (!/^https?:\/\//i.test(tab?.url ?? "")) {
      message = "Switch to an HTTP or HTTPS page to check it.";
    } else {
      const { captureToken } = await chrome.storage.local.get("captureToken");
      if (!captureToken) {
        message = "Pair the test companion to check this page.";
      } else {
        const response = await captureFetch(`${CAPTURE_URL}/check`, captureToken, JSON.stringify({ url: tab.url }));
        if (response?.status === 401) {
          message = "The test companion rejected the token.";
        } else if (response?.status === 403) {
          message = "The test companion rejected this extension origin.";
        } else if (response?.ok) {
          const result = await response.json();
          if (result?.duplicate === true) {
            message = "Already in the vault.";
            href = await bookmarkLink(tab.url);
          }
          if (result?.duplicate === false) message = "Not in the vault.";
        }
      }
    }
  } catch {
    // A check failure must not block the Save button.
  }
  if (request === checkRequest) {
    urlStatus.textContent = message;
    showBookmarkLink(href);
  }
}

async function loadCaptureOptions() {
  const request = ++optionsRequest;
  optionsStatus.textContent = "Loading collection and tag hints…";
  try {
    const { captureToken } = await chrome.storage.local.get("captureToken");
    const response = captureToken ? await captureFetch(`${CAPTURE_URL}/options`, captureToken) : null;
    if (request !== optionsRequest) return;
    if (!captureToken || response?.status === 401) {
      optionsStatus.textContent = "Pair the test companion to load hints.";
      return;
    }
    const options = response?.ok ? await response.json() : null;
    if (request !== optionsRequest) return;
    if (!Array.isArray(options?.collections) || !Array.isArray(options?.tags)) {
      optionsStatus.textContent = "Hints unavailable. You can still save a title and notes.";
      return;
    }
    const previous = collectionInput.value;
    collectionInput.replaceChildren(new Option("No collection hint", ""), ...options.collections.map(name => new Option(name, name)));
    if (options.collections.includes(previous)) collectionInput.value = previous;
    availableTags = options.tags;
    renderTags();
    collectionInput.disabled = tagInput.disabled = addTagButton.disabled = false;
    optionsStatus.textContent = previous && !options.collections.includes(previous) ? "The previous collection is no longer available." : "";
  } catch {
    if (request === optionsRequest) optionsStatus.textContent = "Could not load collection and tag hints.";
  }
}

function renderTags() {
  tagOptions.replaceChildren(...availableTags.filter(name => !selectedTags.has(name)).map(name => new Option(name, name)));
  selectedList.replaceChildren();
  for (const name of selectedTags) {
    const item = document.createElement("li");
    item.textContent = name;
    const remove = document.createElement("button");
    remove.type = "button";
    remove.textContent = "Remove";
    remove.setAttribute("aria-label", `Remove tag ${name}`);
    remove.addEventListener("click", () => {
      selectedTags.delete(name);
      renderTags();
      tagInput.focus();
    });
    item.append(remove);
    selectedList.append(item);
  }
  selectedList.hidden = selectedTags.size === 0;
}

function addTag() {
  const value = tagInput.value.trim();
  if (!value) return true;
  const tag = availableTags.includes(value) ? value : availableTags.find(name => name.toLowerCase() === value.toLowerCase());
  if (!tag) {
    optionsStatus.textContent = "Choose a registered tag from the suggestions.";
    tagInput.focus();
    return false;
  }
  selectedTags.add(tag);
  tagInput.value = "";
  optionsStatus.textContent = "";
  renderTags();
  return true;
}

captureDetails.addEventListener("toggle", () => {
  if (captureDetails.open) return loadCaptureOptions();
});
addTagButton.addEventListener("click", addTag);
tagInput.addEventListener("keydown", event => {
  if (event.key === "Enter" && !event.isComposing && tagInput.value) {
    event.preventDefault();
    addTag();
  }
});

async function saveActiveTab(details) {
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  if (!/^https?:\/\//i.test(tab?.url ?? "")) {
    return "Switch to an HTTP or HTTPS page to save it.";
  }
  const { captureToken } = await chrome.storage.local.get("captureToken");
  if (!captureToken) return "Pair the test companion first.";

  const payload = { url: tab.url, title: details?.title || (tab.title ?? "") };
  if (details?.collection) payload.collection = details.collection;
  if (details?.tags.length) payload.tags = details.tags;
  if (details?.notes) payload.notes = details.notes;
  const body = JSON.stringify(payload);
  if (details) {
    const encoder = new TextEncoder();
    if (encoder.encode(details.notes).length > 4096) return "Use at most 4096 bytes of notes.";
    if (encoder.encode(body).length > 8192) return "The capture is too large. Shorten the title or notes.";
  }
  const response = await captureFetch(CAPTURE_URL, captureToken, body);
  if (!response) return "No response from the test companion on port 9877.";
  if (response.status === 401) return "The test companion rejected the token. Pair it again.";
  if (response.status === 403) return "The test companion rejected this extension origin.";
  if (details && response.status === 409) return "A collection or tag hint is no longer available. Reopen the details and review your choices.";
  if (!response.ok) return `Save failed: HTTP ${response.status}.`;
  const result = await response.json().catch(() => null);
  if (result?.status === "saved" || result?.status === "duplicate") {
    const request = ++checkRequest;
    urlStatus.textContent = "Already in the vault.";
    const href = await bookmarkLink(tab.url).catch(() => "");
    if (request === checkRequest) showBookmarkLink(href);
  }
  if (result?.status === "saved") {
    if (details) {
      detailsForm.reset();
      selectedTags.clear();
      renderTags();
    }
    return "Saved to inbox.";
  }
  if (result?.status === "duplicate") return "This URL is already in the vault.";
  return "Unexpected response from the test companion.";
}

async function save(details) {
  if (saveButton.disabled) return;
  saveButton.disabled = saveDetails.disabled = true;
  if (details) detailsForm.inert = true;
  statusMessage.textContent = "Saving…";
  try {
    statusMessage.textContent = await saveActiveTab(details);
  } catch {
    statusMessage.textContent = "Could not read the active tab or pairing settings.";
  } finally {
    saveButton.disabled = saveDetails.disabled = false;
    if (details) detailsForm.inert = false;
  }
}

saveButton.addEventListener("click", () => save());
detailsForm.addEventListener("submit", event => {
  event.preventDefault();
  if (!addTag()) return;
  return save({ title: titleInput.value.trim(), collection: collectionInput.value, tags: [...selectedTags], notes: notesInput.value });
});

settingsDetails.addEventListener("toggle", () => {
  if (settingsDetails.open) return refreshCompanionStatus();
});
checkCompanionButton.addEventListener("click", async () => {
  checkCompanionButton.disabled = true;
  try {
    await Promise.all([refreshCompanionStatus(), refreshURLStatus(), captureDetails.open && loadCaptureOptions()]);
  } finally {
    checkCompanionButton.disabled = false;
  }
});
clearTokenButton.addEventListener("click", async () => {
  try {
    await chrome.storage.local.remove("captureToken");
    ++companionRequest;
    ++optionsRequest;
    renderPairingState(false);
    availableTags = [];
    selectedTags.clear();
    renderTags();
    collectionInput.replaceChildren(new Option("No collection hint", ""));
    collectionInput.disabled = tagInput.disabled = addTagButton.disabled = true;
    optionsStatus.textContent = "";
    statusMessage.textContent = "Token removed from this browser profile.";
    await refreshURLStatus();
  } catch {
    statusMessage.textContent = "Could not remove the token.";
  }
});

document.getElementById("pair").addEventListener("submit", async (event) => {
  event.preventDefault();
  const captureToken = tokenInput.value;
  if (!/^[0-9a-f]{64}$/i.test(captureToken)) {
    statusMessage.textContent = "Enter the 64-character capture token.";
    return;
  }
  try {
    await chrome.storage.local.set({ captureToken });
    tokenInput.value = "";
    renderPairingState(true);
    statusMessage.textContent = "Token saved in this browser profile.";
    await Promise.all([
      refreshURLStatus(),
      settingsDetails.open && refreshCompanionStatus(),
      captureDetails.open && loadCaptureOptions(),
    ]);
  } catch {
    statusMessage.textContent = "Could not save the token.";
  }
});

void loadPairingState();
void refreshURLStatus();
