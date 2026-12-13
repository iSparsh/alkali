# HTTP API

`alkali serve` exposes the core to a GUI or another client. The Quickshell
window is one client; run the API yourself if you want to build your own.

```sh
alkali serve --addr 127.0.0.1:18081
# The command prints the exact token path; normally:
token=$(cat "$XDG_RUNTIME_DIR/alkali/api-token")

curl -H "Authorization: Bearer $token" http://127.0.0.1:18081/v1/health
curl -H "Authorization: Bearer $token" http://127.0.0.1:18081/v1/status
```

## Search

```sh
curl -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
  -d '{"query":"last year tax return","limit":10}' \
  http://127.0.0.1:18081/v1/search
```

Request fields: `query`, `limit`, `kinds`, `exts`, `after`, `before`,
`no_lexical`, `min_confidence`, `debug`.

## Preview and browse

```sh
curl -H "Authorization: Bearer $token" \
  "http://127.0.0.1:18081/v1/preview?path=$HOME/Documents/tax.pdf"

curl -H "Authorization: Bearer $token" \
  "http://127.0.0.1:18081/v1/folders?path=$HOME"

curl -H "Authorization: Bearer $token" \
  http://127.0.0.1:18081/v1/types
```

`preview` returns the indexed file metadata and chunk text/timestamps. The GUI
uses the local path for images and opens other files with `xdg-open`.

## Index jobs

```sh
curl -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
  -d '{"full":false,"source":"auto"}' \
  http://127.0.0.1:18081/v1/index
```

The response contains a job id. Poll `GET /v1/jobs/{id}` or subscribe to
`GET /v1/jobs/{id}/events` (SSE). Cancel with
`POST /v1/jobs/{id}/cancel`.

## Endpoints

| Method | Path | Purpose |
|---|---|---|
| GET | `/v1/health` | schema, version, capabilities |
| GET | `/v1/status` | index, model and server status |
| POST | `/v1/search` | hybrid semantic search |
| GET | `/v1/preview` | file metadata and chunks |
| GET | `/v1/folders` | child directories for a setup browser |
| GET | `/v1/types` | counts by kind and extension |
| POST | `/v1/index` | start an index job |
| GET | `/v1/jobs/{id}` | job status and progress |
| GET | `/v1/jobs/{id}/events` | progress as SSE |
| POST | `/v1/jobs/{id}/cancel` | cancel a running job |

## Security and lifecycle

The API binds loopback by default and requires a bearer token written with mode
0600 under the runtime directory. `--no-auth` is for local development only.
One server keeps a warm searcher/server for its lifetime; it closes them on
shutdown. `alkali gui` starts an in-process API and passes
`ALKALI_API_URL` and `ALKALI_API_TOKEN` to Quickshell.

See [`ui/README.md`](../ui/README.md) for replacing the GUI.
