# Alkali UI

A standalone Quickshell window that talks to `alkali serve` over HTTP/JSON.
Plain QtQuick with a small custom theme; no DMS, Dux Shell or
`dux-qml-common` dependency.

## Run

```sh
alkali gui
```

`alkali gui` starts a loopback-only API on an ephemeral port, passes
`ALKALI_API_URL` and `ALKALI_API_TOKEN` to Quickshell, and launches this config.
The installer copies `shell.qml` to `$XDG_DATA_HOME/alkali/ui`, so the command
works outside the source checkout. `--ui /path/to/config` overrides it.
Closing the window (or Escape) stops the API and the embedding server.

## Window

`shell.qml` uses a `PanelWindow` layer-shell overlay, the same window family
Dux Shell uses for its launcher:

```qml
WlrLayershell.layer: WlrLayer.Overlay
WlrLayershell.exclusiveZone: -1
WlrLayershell.keyboardFocus: WlrKeyboardFocus.OnDemand
```

The overlay is full-screen and transparent, with a centered 675×450 card. The
outer card frame is rounded at 16 px, while the inner controls stay sharp
(4–8 px). Keyboard focus is on demand: opening the window does not steal typing
from other apps. Click the search field to focus it. `mask` limits input to the card, so clicks outside pass
through to the desktop. No compositor window rule is required.

If you prefer a normal movable toplevel later, replace `PanelWindow` with
`FloatingWindow` and add a compositor rule for `dev.alkali.shell`.

## Swapping the GUI

The QML is a thin client. `alkali gui --ui /path/to/config` launches any
Quickshell config and passes:

```sh
ALKALI_API_URL=http://127.0.0.1:<ephemeral-port>
ALKALI_API_TOKEN=<runtime token>
```

Use those with the endpoints from `alkali serve`, or run `alkali serve`
yourself and point a different client at it. No Go code changes are needed to
replace the window.

## Current scope

- debounced semantic search with an indeterminate loading bar
- ranked result list with kind badges, snippets, and confidence percentage
- core confidence threshold (default 0.5) and no-results state
- text/image preview from indexed chunks
- Open and Copy path actions
- file/chunk counts in the header
- custom QtQuick theme using the current graphite palette (`#141414`,
  `#1e1e1e`, `#abb2bf`, `#e6e6e6`); change the `pal` object in `shell.qml`
  to reskin it

Next: setup/folder picker, file-type filters, index progress via SSE, PDF page
thumbnails, and audio/video preview.

## Dependencies

- `quickshell`
- Qt 6 Quick (`qt6-declarative`)

No background process is left running after the window closes.
