# Capture and optional writes

Start with the [read-only demo](../README.md#try-it-without-a-personal-vault). The packaged desktop stays read-only. Only the companion writes files. Use one write-enabled companion per vault. Stop the prior instance before restarting it with different settings.

## Chrome capture for a personal vault

These commands use the vault from the [setup instructions](../README.md#use-your-own-vault). Run them from the source checkout. Chrome capture does not require the desktop window. The DMG app does not start the capture service. Build the standalone companion for these commands.

1. Create private state for the capture token. Use a new directory. Keep the token file separate from the extension files.

   ```sh
   (
     set -eu
     umask 077
     state="$HOME/.local/state/whiskers"
     mkdir -p "$(dirname "$state")"
     mkdir "$state"
     openssl rand -hex 32 > "$state/capture-token"
   )
   ```

   Use the [local or GitHub Actions build](../README.md#build-the-app-and-the-chrome-extension). Use a permanent directory for the unpacked files.

2. Open `chrome://extensions` in Chrome.
3. Enable **Developer mode**.
4. Select **Load unpacked** and choose the build directory that contains `manifest.json`.
5. Verify the name **Whiskers Bookmarks (Go)** and ID `gbojakjodplhoeahhcjmgiedebppfegn`.
6. Stop the read-only companion on port `9876`.
7. Start the capture companion. Use this command again after a restart.

   ```sh
   env -u WHISKERS_CAPTURE_TOKEN -u WHISKERS_DESKTOP_TOKEN \
     WHISKERS_CAPTURE_ORIGIN=chrome-extension://gbojakjodplhoeahhcjmgiedebppfegn \
     ./whiskers-companion -port 9876 -live-vault "$HOME/Whiskers Vault" \
       -capture-token-file "$HOME/.local/state/whiskers/capture-token"
   ```

8. Open the popup and expand **Settings**.
9. Enter the 64 hexadecimal characters from the private token file. Select **Save token**. Avoid shared clipboards and clipboard history.
10. Check that **Settings** reports paired status and a connected Go companion on `127.0.0.1:9876`.
11. Select **Save this page** on an unbookmarked HTTP or HTTPS page. Expect **Saved to inbox.**
12. Repeat the save. Expect **This URL is already in the vault.** Only one new Markdown file should exist in `_inbox/`.

The generated extension uses port `9876`. The source `extension/` is the separate **test** extension on `9877`. Its unpacked ID depends on the installation path. Do not pair one with the other's token.

### Check pairing and companion status

Open **Settings** in the Chrome extension popup to view whether a capture token is saved in this browser profile and whether the Go companion on `127.0.0.1:9876` (or `127.0.0.1:9877` for the test extension) accepts it. Select **Check status** to retest the companion and the active tab URL. Select **Remove token** to clear the saved token from that browser profile.

Open **Settings** in the Whiskers desktop sidebar to see whether the window uses the portable one-shot reader or the Go companion, along with the expected vault path and connection status. Select **Check companion** (or **Reload snapshot** in the portable app) to retest the connection. Neither settings panel displays tokens.

### Run the Go companion at login (macOS LaunchAgent)

For persistent Chrome capture on macOS, stage a private LaunchAgent for the Go companion instead of running the legacy Python bookmark server. Keep the companion binary, `capture-token`, and logs under a mode `0700` state directory such as `$HOME/.local/state/whiskers`, and pass `-capture-token-file` so the token never appears in the plist.

1. Copy the built `whiskers-companion` binary into `$HOME/.local/state/whiskers/whiskers-companion` (`chmod 700`).
2. Create `$HOME/Library/LaunchAgents/local.whiskers-companion.plist` with `Label` `local.whiskers-companion`, `RunAtLoad` and `KeepAlive` set to `true`, `EnvironmentVariables.WHISKERS_CAPTURE_ORIGIN` set to `chrome-extension://gbojakjodplhoeahhcjmgiedebppfegn`, and `ProgramArguments`:
   - `$HOME/.local/state/whiskers/whiskers-companion`
   - `-port` `9876`
   - `-live-vault` `$HOME/Whiskers Vault`
   - `-capture-token-file` `$HOME/.local/state/whiskers/capture-token`
3. Load, check, reload, or remove the service with `launchctl`:

   ```sh
   domain="gui/$(id -u)"
   plist="$HOME/Library/LaunchAgents/local.whiskers-companion.plist"
   service="$domain/local.whiskers-companion"

   launchctl bootstrap "$domain" "$plist"                                      # start
   launchctl print "$service"                                                  # service status
   curl --noproxy '*' -fsS http://127.0.0.1:9876/bookmarks.json > /dev/null    # API check
   launchctl kickstart -k "$service"                                           # reload
   launchctl bootout "$service" && rm -f "$plist"                              # uninstall
   ```

If your vault is under `~/Documents/` and the companion log reports a permission error, grant Files and Folders access for the companion binary in **System Settings → Privacy & Security**.

### Open the bookmark library

The Go companion serves a local JSON API only. It does not serve a browser web UI at `http://127.0.0.1:9876/`.

Use the Whiskers desktop app to browse your bookmarks:

- Installed Finder bundle: run `open -a Whiskers` or open `Whiskers.app` from **Applications** (or `~/Applications/Whiskers.app`).
- Portable DMG bundle: open `Whiskers.app` and select **Choose vault…** (no companion required).
- Source checkout: run `env -u WHISKERS_DESKTOP_TOKEN ./whiskers-desktop -live-vault "$HOME/Whiskers Vault" -port 9876`.

### Save with details

The popup checks the current tab’s URL when it opens. It shows whether that exact URL is already in the vault. The check does not save anything.

Select **Open in Whiskers** when the popup finds a match. Chrome can ask permission to open the desktop app. The link passes only a SHA-256 URL digest, not the page URL or a bearer token. Whiskers reads its current vault, selects the matching bookmark, and does not edit the vault or open the website. If the portable app asks for a vault, choose the vault that contains the bookmark. The bookmark can also be in the inbox or Trash. The test extension requires a bundled **Whiskers Test** app. Open the updated app from Finder once if Chrome cannot find it.

**Save this page** still works with one click if the check fails or is still in progress.

Select **Save this page** for one-click capture with the current page title. Select **Save with details** to use an optional title, collection hint, tag hints, or private notes. The tag field suggests registered tags as you type. Select **Add** to keep a tag hint, or select **Remove** to discard it. Select **Save details to inbox** to save the capture.

The collection and tags are filing hints in the inbox record. They do not file the bookmark or change the registry. Notes can contain up to 4096 bytes within the 8 KiB capture request limit. The companion saves notes below the private notes marker and does not return them to the extension. A duplicate save does not change an existing record.

The extension loads collection and tag names only when you open the details. The URL check and suggestions require the capture token and use the same host and origin checks as capture. Neither route returns private notes or grants desktop management access. One-click capture does not request suggestions.

## Optional test capture on port 9877

Use the demo vault and a disposable Chrome profile. Do not run the terminal example and the test agent at the same time.

### Terminal

Start this companion instead of the read-only demo. Keep the shell open.

```sh
token=$(openssl rand -hex 32)
env -u WHISKERS_CAPTURE_ORIGIN -u WHISKERS_DESKTOP_TOKEN WHISKERS_CAPTURE_TOKEN="$token" \
  ./whiskers-companion -port 9877 -test-vault "$HOME/Whiskers Demo" &
capture_pid=$!
```

After the companion starts, send this request twice from the same shell:

```sh
printf 'Authorization: Bearer %s\n' "$token" | curl --noproxy '*' -sS -i -H @- \
  -H 'Content-Type: application/json' \
  --data '{"url":"https://reading.example/demo","title":"Demo capture"}' \
  http://127.0.0.1:9877/v1/captures
```

Expect HTTP 201 (`saved`), then HTTP 200 (`duplicate`) with the same path. Stop this companion when you finish:

```sh
kill "$capture_pid"
unset token capture_pid
```

### Chrome and a test LaunchAgent

1. Load the repository's `extension/` directory in a disposable profile.
2. Set `extension_id` to its ID from `chrome://extensions`.
3. Stage the test agent outside the login directory. This requires the companion binary from the README build.

   ```sh
   sh scripts/stage-test-agent.sh "$extension_id" "$HOME/Whiskers Demo"
   state="$HOME/.local/state/whiskers-test"
   domain="gui/$(id -u)"
   service="$domain/local.whiskers-test-companion"
   launchctl bootstrap "$domain" "$state/local.whiskers-test-companion.plist"
   ```

4. Pair **Whiskers Bookmarks (Test)** with the token in `$state/capture-token`.
5. Save a synthetic example page twice to check duplicate handling.
6. Unload the agent when you finish:

   ```sh
   launchctl bootout "$service"
   ```

The script refuses to replace existing test state. To reuse it, use the same `launchctl bootstrap` command without staging it again.

## Trash and restore in the demo

Stop any companion using port `9877` first. Use a new management token, not a Chrome capture token. Run both commands from one shell:

```sh
desktop_token=$(openssl rand -hex 32)
demo="$HOME/Whiskers Demo"
env -u WHISKERS_CAPTURE_TOKEN -u WHISKERS_CAPTURE_ORIGIN WHISKERS_DESKTOP_TOKEN="$desktop_token" \
  ./whiskers-companion -port 9877 -test-vault "$demo" &
companion_pid=$!
```

After the companion starts, run the desktop:

```sh
WHISKERS_DESKTOP_TOKEN="$desktop_token" ./whiskers-desktop -port 9877 -test-vault "$demo"
kill "$companion_pid"
unset desktop_token companion_pid
```

1. Select **Move to Trash** for the demo atlas.
2. Select **Trash** in the sidebar.
3. Select **Restore**. The file returns to `guides/maps/atlas.md`.

Restore requires the original collection and refuses to overwrite a file. Reload after external edits. The companion has no permanent delete action. If a move is interrupted, the next write-enabled companion puts the original file back when it starts. Keep any `.whiskers-move-*` directory that remains, and check the companion log before you recover it by hand. Bulk changes are refused until it is gone.

## Add and file bookmarks in the desktop demo

Use a managed companion and desktop session configured with `WHISKERS_DESKTOP_TOKEN` (on either `-test-vault` or `-live-vault`), as shown in [Trash and restore in the demo](#trash-and-restore-in-the-demo). The portable DMG app and the Chrome capture token cannot use these controls. To use them in the installed app, see [Edit your own vault from the installed app](#edit-your-own-vault-from-the-installed-app).

1. Add `tags: [{name: reference}]` to a new `tags.yaml` in the demo vault if it has no vocabulary file.
2. Select **Add bookmark…** in the desktop sidebar.
3. Enter an HTTP or HTTPS URL and an optional title.
4. Select **Save to inbox**.
5. Select **File…** on that inbox record.
6. Choose an existing collection.
7. Select any existing tags you want to use.
8. Select **File bookmark**.

A duplicate capture does not add a record. Filing does not add vocabulary. It preserves the capture metadata and private notes. If the capture has no notes marker, filing marks its old body as private. Reload after a conflict and review the current record before filing again.

## Edit your own vault from the installed app

You need a vault-bound app from `scripts/package-desktop.sh --live` and a companion LaunchAgent for the same vault. Back up the vault first.

1. Close the app.
2. Turn on editing. Give the path of your LaunchAgent.

   ```sh
   sh scripts/desktop-editing.sh on "$HOME/Library/LaunchAgents/local.whiskers-companion.plist"
   ```

3. Open the app. **Settings** shows **Go companion (managed)**.

The script creates a private desktop token next to the capture token, adds it to the LaunchAgent, names the token file in the app, and reloads the service. It does not rebuild the app. If the companion does not start, the script restores the prior setup. It keeps the LaunchAgent from before the first change as `<plist>.before-editing`. To turn off editing, run it with `off`. The token file stays, but the companion no longer accepts it.

## Undo a change

The sidebar shows **Undo** with the latest change, such as an edit, a move, a bulk tag change, or one enrichment run. Select it, and then select **Confirm**. Undo restores the previous text of every file that the change touched. It does nothing if one of those files has changed since. The companion keeps the last 20 changes in memory, so a restart clears them. Chrome captures are not included.

If the vault is a Git repository, the sidebar also shows the number of uncommitted files and unpushed commits. Whiskers never fetches, commits, or pushes. The portable DMG app does not show this, because Git can run programs that a repository names.

## Edit a filed bookmark in the desktop demo

In a managed companion session, edit a filed bookmark by selecting **Edit…** on the bookmark. The editor can change the title, URL, description, tags, and private notes. It keeps the same Markdown path. You can add registered tags or retain existing tags that are not registered.

The desktop reads private notes through an authorized edit preview. Browser capture responses and general snapshots do not include private notes. If the revision changes, the companion rejects the save. Select **Reload** to read the on-disk version without saving. The editor keeps the fields you changed and updates the other fields from disk. Compare your changes with **On-disk values**. Select a **Use on-disk** button to discard your change to that field. Select **Save my changes** to save the remaining changes. If reload fails, the editor keeps your draft and does not enable Save.

## Move a filed bookmark in the desktop demo

Select **Move…** on a filed bookmark in a managed companion session. Choose an existing destination collection. Select **Move bookmark**. The companion keeps the filename and all Markdown bytes. It rejects stale revisions and does not overwrite an existing file. If you move the bookmark to Trash after a collection move, **Restore** returns it to the new collection.

## Manage collections in the desktop demo

In a managed companion session, select **New collection…** to create a collection. Choose the vault root or an existing collection as its parent.

Select a collection to show **Rename…** and **Edit boundary…**. The rename dialog lists the child collections that will move with the parent. Select **Rename collection** to confirm. Each child keeps its own `README.md`, filing boundary, and bookmarks. A rename does not merge collections or change their Markdown. Restore dependent Trash records before renaming a collection. The companion refuses to overwrite an existing directory.

The filing boundary is the first nonblank line in `README.md` that does not start with `#`. **Edit boundary…** changes that line only. If the collection changes while the dialog is open, close the dialog and review the latest version before trying again.

## Preview and apply a collection merge

In a managed companion session, select the source collection. Select **Preview merge…**. Choose a destination collection. Select **Preview**.

The preview separates bookmark moves from filename collisions. It shows the current and proposed value for each affected inbox hint and pending proposal. Only bookmarks directly in the source collection are candidates for a move. Child collections and other source entries are not moved. A proposal inside a child collection can still reference the source.

Closing before applying writes nothing. Confirm the checkbox and select **Apply merge** to revalidate every affected file and apply the preview. Colliding moves receive hash-suffixed filenames so no existing file is overwritten. The source directory is removed only when no excluded files, child collections, dependent Trash records, or failures remain.

## Manage tags in the desktop demo

In a managed companion session, select **Manage tags…**. Select a registered tag to see its aliases and usage counts. Each count includes records with an exact match for the tag name in that field. Trash and failed records are not included.

Use **Create tag** to add a lowercase tag name and a description. Use **Add alias** to add another label for a registered tag. These actions change only `tags.yaml`. The companion rejects duplicate names and aliases. If the registry changes before you save, close the dialog and review the current tags.

Select **Preview rename**, **Preview merge**, or **Preview removal** to compare the current and proposed values. The preview lists changes to `tags.yaml`, bookmark tags, pending proposals, and inbox hints. Renaming keeps the tag description and aliases. Merging shows the source name and aliases on the destination entry. Closing before applying writes nothing. If an affected file cannot be rewritten safely, the preview lists it and the change cannot be applied until you fix that file. Confirm the checkbox and select **Apply tag change** to revalidate the registry and all affected records before writing. The companion updates `tags.yaml` last. If a file fails, the old tag stays registered and you can preview the change again to finish it.

## Desktop write contract

The portable Finder app can browse with its one-shot snapshot helper. The helper does not need a network listener or a token. Keep that read path independent of the companion service.

The desktop sends all edits to one write-enabled companion for the selected vault. It never edits vault files directly. Require explicit management setup on numeric loopback and verify the vault identity before enabling edits. If the companion is absent or serves another vault, keep portable browsing available and keep edits disabled. The extension capture token does not authorize desktop edits.

1. Load a snapshot to preview a change. Keep the vault identity, record path, and exact file revision from that snapshot.
2. Send those fields with the requested change and desktop management token. Never put the token in a URL.
3. Authenticate the request before taking the companion's vault mutex. Under that mutex, check the vault identity, current revision, and destination before writing. Keep the lock through publication or rollback.
4. Treat a conflict as a request to reload and review. Keep the user's unsaved input. Do not retry the write automatically with a newer revision.

Trash and restore already use snapshot revisions and return HTTP `409` on a stale revision. Their request vault identity check runs before the mutex because the companion's open vault does not change. Bookmark edits recheck the exact staged bytes before publication. A bulk change must revalidate every affected file before applying the preview.

The companion uses a mutex to serialize requests in one process. A companion with a capture or desktop management token also takes an exclusive OS advisory lock on the opened vault directory before it starts listening. It holds the lock until it exits. A second write-enabled companion fails on the same vault, even on another port or through a symlink. No lock file is created. Read-only companions and the Finder helper do not take the lock.

Stop any older write-enabled companion before starting this version. Older versions do not take the lock.

Obsidian and external agents do not take the companion lock. Revision checks and no-overwrite publication protect against detected conflicts. They do not make concurrent changes from external tools atomic.
