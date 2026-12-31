# Third-party notices

## Whiskers code origins

Whiskers is original code by Ali Tayarani, licensed under the [MIT License](LICENSE).

The desktop web interface in `cmd/whiskers-desktop/web/` was adapted from the author's local bookmark browser UI for Wails v3.

## Color palette

`cmd/whiskers-desktop/web/static/style.css` uses color values from the **Catppuccin Latte** and **Catppuccin Mocha** palettes (`https://catppuccin.com/palette`).

- License: MIT License
- Copyright (c) 2021 Catppuccin

## Ghostty theme parser

`extension/palette.mjs` contains Desktop Kit `v0.5.0`'s [Ghostty appearance module](https://github.com/atayarani/desktop-kit/blob/a6e2ba606a956bcb47d2b6852ec59c90b810e3b0/web/appearance/ghostty.mjs).
The file includes the MIT License and copyright notice.

## Shared tag helpers

`cmd/whiskers-desktop/web/static/tags.mjs` contains Desktop Kit `v0.4.0`'s [tag helpers](https://github.com/atayarani/desktop-kit/blob/b3214d4a307a556ef1109a3033513f183bd8ad3a/web/tags/tags.mjs).
The file includes the MIT License and copyright notice.

## Go module dependencies

The source checkout does not contain binaries. The app build includes the Go toolchain notices and the notices for the modules it compiles.

### Direct dependencies

- `github.com/atayarani/desktop-kit` (`v0.2.0`) — MIT License, Copyright (c) 2026 Ali Tayarani
- `github.com/wailsapp/wails/v3` (`v3.1.0`) — MIT License, Copyright (c) 2018-Present Lea Anthony
- `golang.org/x/net` (`v0.60.0`) — BSD 3-Clause License, Copyright 2009 The Go Authors
- `gopkg.in/yaml.v3` (`v3.0.1`) — MIT License (libyaml port, Copyright (c) 2006-2011 Kirill Simonov) and Apache License 2.0 (Copyright 2011-2016 Canonical Ltd.)

### Indirect dependencies in `go.mod`

- `github.com/coder/websocket` (`v1.8.14`) — ISC License, Copyright (c) 2025 Coder
- `github.com/ebitengine/purego` (`v0.11.1`) — Apache License 2.0
- `github.com/go-ole/go-ole` (`v1.3.0`) — MIT License, Copyright (c) 2013-2017 Yasuhiro Matsumoto
- `github.com/godbus/dbus/v5` (`v5.2.2`) — BSD 2-Clause License, Copyright (c) 2013, Georg Reinke, Google
- `golang.org/x/sys` (`v0.48.0`) — BSD 3-Clause License, Copyright 2009 The Go Authors
- `golang.org/x/term` (`v0.46.0`) — BSD 3-Clause License, Copyright 2009 The Go Authors
