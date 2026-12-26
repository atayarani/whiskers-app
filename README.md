# Whiskers

Whiskers is a macOS bookmark browser for a directory of Markdown files. Search by title, URL, or description. Filter by collection or tag. Save the active Chrome tab to the inbox with an optional extension.

The Wails desktop reads a snapshot from a local Go companion. The Markdown files are the database. Whiskers does not run Git, sync your files, or require Obsidian.

The source checkout does not contain a bookmark collection or prebuilt binaries. The extension is available only as an unpacked build, not through the Chrome Web Store. Keep your vault and its Git history outside the source checkout.

## Why Whiskers?

[Raindrop.io](https://raindrop.io/) inspired the app, so “My Favorite Things” felt like a natural place to find its name. In the song, raindrops on roses come just before whiskers on kittens.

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

For a read-only Finder app, keep the companion running separately. Run one of these commands:

```sh
sh scripts/package-desktop.sh --live "$HOME/Whiskers Vault"
sh scripts/package-desktop.sh --test "$HOME/Whiskers Demo"
```

The script creates `~/Applications/Whiskers.app` or `~/Applications/Whiskers Test.app`. It refuses to overwrite either bundle. The ad-hoc signature is for local use. The bundle contains an absolute vault path, not a pairing token. Do not publish it.

See [Capture and optional writes](docs/capture.md) for Chrome pairing, terminal capture, Trash, restore, and the test LaunchAgent. Building the app alone does not install a login service.

## Build the app and the Chrome extension

The app and extension have separate builds. Run these commands from the source checkout.

```sh
mkdir -p dist
sh scripts/build-app.sh dist/app
node scripts/build-live-extension.cjs dist/extension
```

- **App:** Build on macOS with Go and Xcode Command Line Tools. The build creates two binaries for the host architecture and includes license notices. Use them in place of the binaries in the demo commands. The build does not include a vault path or a Finder bundle.
- **Chrome extension:** Build with Node.js 22 or later. Load `dist/extension` as an unpacked extension. Follow the [capture guide](docs/capture.md) to pair it. The build does not create a token.
- Both builds require a new output directory. To rebuild, use a different output directory or remove the old build first.

### GitHub Actions and versions

The **App** and **Chrome extension** workflows run separately on pushes to `main` and on version tags such as `v0.1.0`. Start either workflow manually from the **Actions** tab.

Download each build from its workflow run. For the app, extract the downloaded ZIP, then extract `whiskers-app.tar.gz` to keep the executable permissions. For Chrome, extract the ZIP and load the directory that contains `manifest.json`.

Use `main` for development. When you want to mark a version, tag a tested commit on `main` and push only that tag:

```sh
git tag -a v0.1.0 -m "Whiskers v0.1.0"
git push origin v0.1.0
```

A tag runs both builds but does not create a GitHub Release or publish to the Chrome Web Store. The app build is not notarized. The Chrome manifest version is separate from the Git tag.

## Development

```sh
go mod verify
go test -race ./...
node --test tests/extension.test.cjs
```

The tests use temporary data. Use synthetic examples in issues and pull requests. Do not attach personal bookmark files, private URLs, logs, or tokens.

## License

[MIT](LICENSE) for Whiskers. See [Third-party notices](THIRD_PARTY_NOTICES.md) for the palette, code origins, and dependency licenses.
