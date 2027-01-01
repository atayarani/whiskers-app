# Whiskers

Whiskers is a macOS bookmark browser for a directory of Markdown files. Search by title, URL, or description. Filter by collection or tag. Save the active Chrome tab to the inbox with an optional extension.

The Wails desktop reads a snapshot from a local Go companion. The Markdown files are the database. Whiskers does not run Git, sync your files, or require Obsidian.

The source checkout does not contain a bookmark collection or prebuilt binaries. The extension is available only as an unpacked build, not through the Chrome Web Store. Keep your vault and its Git history outside the source checkout.

## Why Whiskers?

[Raindrop.io](https://raindrop.io/) inspired the app, so “My Favorite Things” felt like a natural place to find its name. In the song, raindrops on roses come just before whiskers on kittens.

## Install Whiskers from a DMG

1. Download the DMG for your Mac from [Releases](https://github.com/atayarani/whiskers-app/releases).
2. Open the DMG.
3. Drag `Whiskers.app` to **Applications**.
4. Open Whiskers and select **Choose vault…**.
5. Select a compatible vault or the demo vault described below.

Whiskers opens that vault again at the next launch and lets you edit it. Select **Open vault read-only…** to browse without changes. For editing, the app starts its bundled companion and stops it when you quit. It does not install a login service or start Chrome capture. See [the desktop app guide](docs/desktop.md) for backups, existing services, and migration from a vault-bound app.

The GitHub build targets Apple silicon. The app uses an ad-hoc signature and does not have Apple notarization.

### If Gatekeeper blocks the app

Use these steps only for a DMG from the official [Whiskers Releases page](https://github.com/atayarani/whiskers-app/releases). If macOS reports malware or says the app is damaged, stop.

1. Try to open the copy of Whiskers in **Applications**.
2. Open **System Settings → Privacy & Security**.
3. Select **Open Anyway** next to the Whiskers notice.
4. Confirm the prompt.

If **Open Anyway** is not available, do not disable Gatekeeper. A managed Mac can block this option.

## Try it without a personal vault

Use macOS 27 or later, Xcode Command Line Tools, and Go 1.26 or later with cgo enabled. The desktop uses the system WebKit. The following commands run from the repository root. The Chrome build and extension tests also need Node.js 22 or later.

1. Build the companion and desktop.

   ```sh
   go build -trimpath -o . ./cmd/...
   ```

2. Create a private demo with two synthetic bookmarks. This command refuses to reuse an existing directory.

   ```sh
   (
     set -eu
     umask 077
     demo="$HOME/Whiskers Demo"
     mkdir "$demo"
     mkdir -p "$demo/_inbox" "$demo/guides/maps"
     printf '%s\n' '# Bookmarks Vault — Test Fixture' > "$demo/AGENTS.md"
     printf '%s\n' '# Maps' > "$demo/guides/maps/README.md"
     printf '%s\n' '---' 'url: https://maps.example/atlas' 'title: Field atlas' \
       'tags: [maps, reference]' '---' 'A pocket atlas.' '<!-- /llm-managed -->' \
       'My notes stay below the marker.' > "$demo/guides/maps/atlas.md"
     printf '%s\n' '---' 'url: https://reading.example/next' 'title: Read next' \
       '---' > "$demo/_inbox/next.md"
   )
   ```

3. Start the read-only companion. Leave it running.

   ```sh
   env -u WHISKERS_CAPTURE_TOKEN -u WHISKERS_CAPTURE_ORIGIN -u WHISKERS_DESKTOP_TOKEN \
     ./whiskers-companion -test-vault "$HOME/Whiskers Demo" -port 9877
   ```

4. Start the desktop in a second terminal from the same checkout.

   ```sh
   env -u WHISKERS_DESKTOP_TOKEN ./whiskers-desktop -test-vault "$HOME/Whiskers Demo" -port 9877
   ```

The window should show **1 filed · 1 inbox**. Search for `atlas` to see the nested collection. Use **Reload bookmarks** after you edit a file. Stop the companion with `Ctrl-C` when you finish.

## Use your own vault

Read [Security and privacy](SECURITY.md) first. The companion listens only on `127.0.0.1`, but local programs can read the bookmark list **without a token**. Use it only on a trusted computer.

1. Create a new vault outside this checkout. This example uses a separate directory from the demo.

   ```sh
   (
     set -eu
     umask 077
     vault="$HOME/Whiskers Vault"
     mkdir "$vault"
     mkdir "$vault/_inbox"
     printf '%s\n' '# Bookmarks Vault — Agent Contract' > "$vault/AGENTS.md"
   )
   ```

2. Start the companion in read-only mode.

   ```sh
   env -u WHISKERS_CAPTURE_TOKEN -u WHISKERS_CAPTURE_ORIGIN -u WHISKERS_DESKTOP_TOKEN \
     ./whiskers-companion -live-vault "$HOME/Whiskers Vault" -port 9876
   ```

3. Start the desktop from a second terminal.

   ```sh
   env -u WHISKERS_DESKTOP_TOKEN ./whiskers-desktop -live-vault "$HOME/Whiskers Vault" -port 9876
   ```

For an existing compatible vault, use its absolute path in both commands. Do not run the creation block on an existing directory. The companion checks the first line of `AGENTS.md` and requires `_inbox/`. Never change the marker to bypass the test guard. The desktop rejects a different vault path.

### Markdown format

- Each bookmark is a UTF-8 `.md` file with YAML frontmatter and an HTTP or HTTPS `url`. The demo shows both record types.
- A collection is a directory with a `README.md`. Nested collections use their full relative paths. The root is not a collection.
- Filed bookmarks use inline `tags: [maps, reference]`. The reader ignores block-style tag lists. Inbox records use `imported_tags` instead.
- The text above `<!-- /llm-managed -->` is the description. Without that marker, the reader can display the entire body. Add the marker before private notes.
- `_inbox/` holds pending records. Optional `_broken/` and `_unsorted/` hold filed records. `_trash/` does not count toward the active total.
- Whiskers does not automatically file or enrich captures. You can manage the files with a text editor. Back up your vault before enabling writes.

### Optional local builds

`make build` creates the DMG in `dist/`. `make install-desktop` installs it in `/Applications`. `make help` lists the other commands.

The scripts that package an app for one vault are deprecated. See [Move from a vault-bound app](docs/desktop.md#move-from-a-vault-bound-app).

See [Capture and optional writes](docs/capture.md) for Chrome pairing, macOS LaunchAgent setup, terminal capture, Trash, restore, and the test LaunchAgent. Building the app alone does not install a login service.

## Build the app and the Chrome extension

The app and extension have separate builds. Run these commands from the source checkout.

```sh
mkdir -p dist
sh scripts/build-dmg.sh dist/dmg
node scripts/build-live-extension.cjs dist/extension
```

- **App:** Run `make build`, or build on macOS with Go and Xcode Command Line Tools. The DMG contains a Finder app for the host architecture. It does not embed a vault path. To build only the two terminal binaries, run `sh scripts/build-app.sh dist/app`.
- **Chrome extension:** Build with Node.js 22 or later. Load `dist/extension` as an unpacked extension. Follow the [capture guide](docs/capture.md) to pair it. The build does not create a token.
- Both builds require a new output directory. To rebuild, use a different output directory or remove the old build first.

### GitHub Actions and versions

A push to `main` builds only the components affected by the changed paths. A shared input such as `LICENSE` triggers both builds. Start either workflow manually from the **Actions** tab. Main and manual builds keep their files as workflow artifacts.

Tag a tested commit on `main` when you want to release that component:

| Tag | GitHub release asset |
|---|---|
| `app-v0.1.0` | macOS DMG |
| `extension-v1.0.0` | Unpacked Chrome extension ZIP |

```sh
git tag -a app-v0.1.0 -m "Whiskers app v0.1.0"
git push origin app-v0.1.0
```

Push only the tag for the component you want to release. The Chrome manifest version is separate from the Git tag. An extension tag does not publish to the Chrome Web Store.

## Preview a Raindrop import

1. Open a vault in Whiskers.
2. Select **Preview Raindrop import…** in the sidebar.
3. Choose a Raindrop HTML export in Netscape bookmark format.

The preview shows new, duplicate, invalid, and skipped entries. It compares URLs with the current vault snapshot and with earlier entries in the export. It skips entries without a URL and links that do not use HTTP or HTTPS. It shows the exported folder, tags, and date without mapping them to the vault. It displays valid dates in UTC. The preview accepts UTF-8 exports up to 8 MiB and 10,000 entries. It never opens the links or writes to the vault.

In a [managed companion](docs/capture.md#add-and-file-bookmarks-in-the-desktop-demo) session, the preview also lets you map tags and folders for new bookmarks. It suggests existing tag names, unambiguous tag aliases, and matching full collection paths. Choose an existing target, skip the hint, or propose a new target. For a new tag, enter its canonical name and a description. For a new collection, enter a new path and a one-line filing boundary that says what belongs there. Use a top-level path or a path under an existing collection.

Select **Approve mapping plan** to review the resolved bookmark hints and the additions you approved. Approval and closing the preview do not write to the vault. Loading another export or editing a mapping clears the approval.

Select **Queue approved bookmarks** to create the approved vocabulary and save the new bookmarks in `_inbox/` with their mapped hints. Whiskers shows progress and failures, and it does not start enrichment. If an import stops or some bookmarks fail, correct the cause and select **Retry approved import**. The companion checks the current vault before each batch and does not duplicate bookmarks it already saved. Closing the preview before you select Queue writes nothing.

## Check vault health

Open **Vault health…** from the sidebar. Select **Refresh report** to read the current vault again. Opening or refreshing the report does not change files or check links online.

- **Possible duplicates:** Compare active filed and inbox URLs without fragments, a final slash, or host case. Keep the query, path, and scheme.
- **Missing descriptions and pending reviews:** Check active bookmarks in user collections for an empty managed description or a review flag.
- **Unused and similar tags:** Check registered names and aliases against active filed tags. Flag similar registered names after you ignore case and separators. For names of four or more characters, also flag names one edit apart.
- **Sparse or empty collections:** List user collections with fewer than three active bookmarks. Count nested collections separately.

Select **Check links** to check saved public HTTP and HTTPS URLs outside Trash. The check sends GET requests without browser credentials and does not change files. It lists HTTP `404`, `410`, and `451` separately from access restrictions, rate limits, and transient failures. A site can respond differently in your browser. The check skips private addresses, URLs with credentials, and nonstandard ports. Select **Cancel link check** or close the report to stop the check.

In a managed companion session, select **Preview move…** next to an active filed bookmark with a confirmed HTTP `404`, `410`, or `451`. The preview shows the source, the destination in `_broken/`, and changes to `status` and `broken_at`. Select **Confirm move** to apply the correction. The move preserves the bookmark body and rejects stale previews and filename collisions. Other health findings do not propose automatic edits.

## Review pending bookmarks

In a managed companion session, open **Review queue…** to review filed bookmarks marked `needs_review: true`. Select **Skip** to leave a bookmark unchanged. Skipped bookmarks return when you reopen the queue.

Choose a review action and confirm it before you apply it. You can accept selected proposed tags, reject proposals, choose an existing collection, or confirm the current placement. Accepting selected tags rejects the other proposed tags. Resolve a proposed collection before you accept tags. Low-confidence bookmarks remain pending until you confirm their placement.

Create a proposed tag with **Manage tags** before you accept it. Create a new collection separately before you select it. These actions require separate approval. The review queue does not create vocabulary. It rejects stale bookmark revisions and destination collisions.

## Everyday controls

Select **Open** to view a saved page in your browser. When you file an inbox bookmark, Whiskers suggests collections and up to five registered tags from the saved title, address, and similar reviewed bookmarks, without fetching the page. Each suggestion shows its evidence. Inferred tags stay separate from **Selected tags** until you add them. **Move bookmark** does not show inbox suggestions. In a managed companion session, **Undo** reverses the latest change. If the vault is a Git repository, the sidebar shows uncommitted files and unpushed commits. See [undo](docs/capture.md#undo-a-change) and [editing your own vault](docs/capture.md#edit-your-own-vault-from-the-installed-app).

## Enrich inbox bookmarks

In a managed companion session, open **Enrich inbox…** to preview deterministic metadata extraction and classification without an AI model or third-party search. Select **Extract and preview** to fetch queued `_inbox/` pages under the same public-address network rules as **Check links**. Preview does not write files.

Whiskers extracts `<title>`, `<meta name="description">`, Open Graph fields, JSON-LD author and publication metadata, and `<link rel="canonical">` hints. It keeps the saved URL unchanged and falls back to the capture title when a page is sparse or blocked. It removes platform text from titles and descriptions, such as follower counts, site names, and email addresses. For a home page, it keeps the name of the site and removes the slogan. It marks Instagram profiles, posts, and reels, and shows the creator profile of a post without changing the saved URL.

To classify a page, Whiskers applies registered tag aliases and descriptions from `tags.yaml`, optional exact-host rules from `domain_rules.yaml`, and similarity to your reviewed bookmarks across sites. Host popularity alone never suggests a collection or a topical tag. Both **File inbox bookmark** and **Enrich inbox…** show **Suggested** collections above **All collections** with the reason for each selected collection, and show up to five ranked **Suggested tags** separately from **Selected tags**. Inferred tags are never added without your approval. The preview says why it suggests a collection, how strong the evidence is, and which other collections are possible. A profile bio helps to find similar profiles, but Whiskers leaves out interests such as “loves cooking”. It does not use post captions. If most of your bookmarks from a site have the tag that names the site, such as `instagram`, Whiskers offers that tag last.

If an imported folder has the same name as the heading of a collection README, Whiskers suggests that collection. It leaves out an imported tag that names another site, such as `imdb`, when most bookmarks with that tag are on that site. On a home page, it changes an imported tag such as `creators` to `creator-platform` if you have that tag.

Only a domain rule or an exact imported collection path files a complete page without review. Every other suggestion is marked `needs_review: true`, and so are sparse and blocked pages. Captures without a clear suggestion remain in `_inbox/`. In a library with fewer than 50 reviewed filings, words shared with a collection boundary can also suggest a collection. Imported tags that are not registered become proposed tags for the review queue. Enrichment never creates tags or collections.

Before you apply, you can change the title, description, tags, and collection of each capture. You can also place a capture that has no suggestion. Clear **Select** to leave a capture unchanged. A placement stays flagged for review until you select **I checked the collection and tags**, which choosing a collection selects for you. Whiskers then adds no review flag. It keeps imported tags and folder names that you did not use as `imported_tags` and `imported_collection`. For a post, you can save the creator profile instead. Whiskers then keeps the post address in `captured_url`. Unfinished choices stay on your computer, also after a restart. Whiskers drops them if the capture changes.

Select **Apply selected** to file those captures, move redundant `_inbox/` duplicates reversibly to `_trash/`, and route unreachable captures to `_failed/fetch/` with appended failure timestamps. Enable **Include failed captures** before previewing to retry all `_failed/fetch/` records. Filing and failure updates preserve `web_search` consent frontmatter, unknown frontmatter, and private notes below `<!-- /llm-managed -->`.

### Resolve failed captures

Select **Show failed captures** to list the records in `_failed/fetch/` with the last recorded reason. This does not send a request. You can show one kind of failure:

| Kind | Meaning |
|---|---|
| Page removed | The site answered 404, 410, or 451 |
| Site no longer exists | The host name was not found |
| Site blocks automated requests | The site answered 403 or 405 |
| Needs sign-in | The site answered 401 or 407 |
| Private network address | Whiskers does not fetch private addresses |
| Blocked by a DNS filter | Your DNS service answers `0.0.0.0` for this site |
| Temporary problem | A timeout, a rate limit, or a server error. A later retry can work |

Select the captures that you want to change:

- **Retry selected** reads only those pages again. It writes nothing.
- **File in a collection** files a capture without its page. Whiskers suggests a title from the address. Correct it before you apply.
- **Move to Trash** keeps the record in `_trash/`. If you restore it, it returns to `_inbox/`.

**Apply selected** changes only the selected captures that you can see. **Undo** reverses the whole run.

## Import a Ghostty theme

Open **Appearance** in the desktop sidebar or the Chrome extension popup. Select **System**, **Light**, or **Dark** from the theme selector.

Select **Import Ghostty theme** to choose one or more Ghostty theme files, including files without an extension. Select an imported theme in the selector. Importing a file with the same name updates the saved theme.

Whiskers imports colors only. The desktop and each Chrome profile save their own themes locally. Select **Remove theme** to remove the active Ghostty theme and return to **System**.

## Development

```sh
make check
```

The tests use temporary data. Use synthetic examples in issues and pull requests. Do not attach personal bookmark files, private URLs, logs, or tokens.

## License

[MIT](LICENSE) for Whiskers. See [Third-party notices](THIRD_PARTY_NOTICES.md) for the palette, code origins, and dependency licenses.
