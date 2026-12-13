# Alkali UI

A standalone Quickshell window that talks to `alkali serve` over HTTP/JSON.
The QML layer is intentionally separate from the Go core and API.

## Run

```sh
git submodule update --init --recursive
alkali gui
```

`alkali gui` starts a loopback-only API on an ephemeral port, passes
`ALKALI_API_URL` and `ALKALI_API_TOKEN` to Quickshell, and launches this config.
Nothing is written to a shell config.

## Dux components

`DCommon` is a symlink to the pinned [`dux-qml-common`](../dux-qml-common)
submodule. It provides the shared Dux widgets and Material 3 tokens. The
`Common/` and `Services/` stubs are copied from `dux-qml-common` (MIT, Avenge
Media LLC); keep their license notices when changing them.

Dux Shell's own launcher modules are not used: they depend on DMS services and
layer-shell. This window is a normal `FloatingWindow`.

## Hyprland window rule

The window class is `dev.alkali.shell`. If your compositor tiles it, add a
DMS-managed rule instead of editing compositor config by hand:

```sh
dms config windowrules add hyprland \
  '{"name":"Alkali","enabled":true,"matchCriteria":{"appId":"^(dev\\.alkali\\.shell)$"},"actions":{"openFloating":true,"sizeWidth":"1080","sizeHeight":"720"}}'
```

List it with `dms config windowrules list`. Remove it with:

```sh
dms config windowrules remove hyprland <id>
```

## Current scope

- search field with debounce
- ranked result list with kind icons and snippets
- text/image preview from indexed chunks
- Open and Copy path actions
- index count in the header

Next: setup/folder picker, file-type filters, index progress via SSE, PDF page
thumbnails, and audio/video preview.

## Quickshell note

Stock Quickshell 0.3.2 logs a benign `iconThemeRevision` warning from DCommon.
It does not affect the window.
