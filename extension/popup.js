const CAPTURE_URL = "http://127.0.0.1:9877/v1/captures";
const saveButton = document.getElementById("save");
const tokenInput = document.getElementById("token");
const statusMessage = document.getElementById("status");

async function saveActiveTab() {
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  if (!/^https?:\/\//i.test(tab?.url ?? "")) {
    return "Switch to an HTTP or HTTPS page to save it.";
  }
  const { captureToken } = await chrome.storage.local.get("captureToken");
  if (!captureToken) return "Pair the test companion first.";

  const response = await fetch(CAPTURE_URL, {
    method: "POST",
    headers: {
      "Authorization": `Bearer ${captureToken}`,
      "Content-Type": "application/json",
    },
    body: JSON.stringify({ url: tab.url, title: tab.title ?? "" }),
    redirect: "error",
    credentials: "omit",
    signal: AbortSignal.timeout(8_000),
  }).catch(() => null);
  if (!response) return "No response from the test companion on port 9877.";
  if (response.status === 401) return "The test companion rejected the token. Pair it again.";
  if (!response.ok) return `Save failed: HTTP ${response.status}.`;
  const result = await response.json().catch(() => null);
  if (result?.status === "saved") return "Saved to inbox.";
  if (result?.status === "duplicate") return "This URL is already in the vault.";
  return "Unexpected response from the test companion.";
}

saveButton.addEventListener("click", async () => {
  saveButton.disabled = true;
  statusMessage.textContent = "Saving…";
  try {
    statusMessage.textContent = await saveActiveTab();
  } catch {
    statusMessage.textContent = "Could not read the active tab or pairing settings.";
  } finally {
    saveButton.disabled = false;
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
    statusMessage.textContent = "Token saved in this browser profile.";
  } catch {
    statusMessage.textContent = "Could not save the token.";
  }
});
