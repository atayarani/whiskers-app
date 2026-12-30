# The Whiskers desktop app

One DMG contains one `Whiskers.app` for every vault. You do not need a bundle for each vault.

## Install and first launch

1. Open the DMG.
2. Drag `Whiskers.app` to **Applications**.
3. Open Whiskers.
4. Select **Choose vault…** to edit, or **Open vault read-only…** to browse.
5. Select an existing vault. Whiskers never creates a vault.

The app shows **Read-write** or **Read-only** above the bookmarks, with the reason. Later launches open the same vault.

From a source checkout, `make install-desktop` installs a new app and `make update-desktop` replaces it. Set `APP_DIR` to use a folder other than `/Applications`. Quit the app before an update. An update changes only the app bundle.

## Files that the app uses

| File | Content |
| --- | --- |
| `~/.config/whiskers/desktop.json` | Live vault path, port, token file path, and read-only choice |
| `~/.config/whiskers/desktop-test.json` | The same for a test vault |
| `~/.config/whiskers/desktop-token`, `desktop-test-token` | Desktop tokens that the app creates |
| `~/.local/state/whiskers/backups`, `~/.local/state/whiskers-test/backups` | Backups |

`XDG_CONFIG_HOME` and `XDG_STATE_HOME` replace `~/.config` and `~/.local/state` if they are absolute paths. Folders have mode `0700` and files have mode `0600`. The app refuses a shared or linked preference file.

The first line of `AGENTS.md` decides if a vault is live or test. The default port is `9876` for a live vault and `9877` for a test vault. At launch, the app opens the vault that you chose last. It uses the newer of the two preference files.

## Companion modes

Before it edits, the app checks the vault marker, the saved path, and the writer lock.

- **Started by the app:** If nothing answers on the port and no writer holds the vault, the app starts the companion inside the bundle. This companion accepts only the desktop token. It does not capture from Chrome. It stops when the app quits.
- **Existing service:** The app uses a companion that serves the same vault, holds the writer lock, and accepts the desktop token. It does not stop that service.
- **Stopped service:** If an existing service stops, the app becomes read-only and no longer sends the token. Select **Retry editing**.
- **Recovery:** In all other cases the app stays read-only and shows the reason. Correct it, then select **Retry editing**.

Whiskers never installs a LaunchAgent. A companion that interrupted a move restores the file at its next start, and the app shows the restored name.

### Add desktop editing to a capture service

A service from `make setup` accepts only the Chrome capture token. It holds the writer lock, so the app stays read-only. To edit while the service runs, add a separate desktop token to the service:

1. Run `make setup` to update the companion binary.
2. Run `make stop`.
3. Run these commands.

   ```sh
   token="$HOME/.local/state/whiskers/desktop-token"
   plist="$HOME/Library/LaunchAgents/local.whiskers-companion.plist"
   (umask 077; set -C; openssl rand -hex 32 > "$token")
   plutil -insert ProgramArguments -string -desktop-token-file -append "$plist"
   plutil -insert ProgramArguments -string "$token" -append "$plist"
   ```

4. Run `make start`.

The app finds this token file. The desktop token must differ from the capture token.

## Read-only mode

Select **Open read-only** in the app, or start the app with `-read-only`:

```sh
open -a Whiskers --args -read-only
```

The flag takes precedence over the saved choice. The Go backend refuses every change. The app starts no companion, so it does not recover interrupted moves. Other programs can still change the vault.

## Back up and restore

Select **Back up vault…**. The backup contains every file in the vault, including private notes, registry files, Trash, and hidden files such as `.git`. Sockets are not copied. Whiskers checks that no file changed during the copy, compares the copy, and does a test restore. A failed backup removes only its own folder.

While you edit, the companion makes the backup. In read-only mode, the app makes it. It refuses if another companion holds the writer lock. `make backup VAULT=/absolute/path` has the same limit.

An existing service from an older version cannot make a backup. Run `make setup` and `make restart` to update it.

To restore, copy the `vault` folder from the backup to a new location with Finder. Then select it with **Choose vault…**. Do not copy it over the current vault.

## Move from a vault-bound app

Earlier versions used `scripts/package-desktop.sh` to make `~/Applications/Whiskers.app` or `Whiskers Test.app` for one vault. Those apps still read their bundled `live-target.json` or `test-target.json`. The new app does not change them.

1. Back up the vault.
2. Quit the old app.
3. Install the new app in `/Applications`.
4. Open `/Applications/Whiskers.app` and choose the same vault.
5. Make one edit, quit, and open the app again.

If `~/Applications` still has the old app for the same vault, the new app uses its token file path and port. It does not change the old app. If the old app has no token file, and your service uses a token in another folder, the new app stays read-only. Then set `tokenFile` in `desktop.json` to that file. An existing file must have mode `0600`.

**Rollback:** Quit the new app. Open the old app. The old app ignores `~/.config/whiskers`. A rollback of the app does not restore an older vault.

Both live apps use the `whiskers://` URL scheme, so macOS selects one of them for **Open in Whiskers**. Keep the old app until you trust the new one. Remove it only when you decide to.

The new app registers `whiskers://` and `whiskers-test://`. It accepts `whiskers://` only for a live vault and `whiskers-test://` only for a test vault. An old `Whiskers Test.app` also registers `whiskers-test://`, so macOS selects one of them.

The scripts `package-desktop.sh`, `package-test-desktop.sh`, and `desktop-editing.sh` are deprecated.

## Differences from a vault-bound app

The new app does not show the Git summary. Git can run programs that a repository names, and this app can open any folder that you choose.
