# caddy-insistent

A Caddy v2 plugin that enforces response headers a site cannot remove, and
confines the files a site serves to a set of allowed directories.

Caddy's `header` directive can be undone by a later handler, and a `handle`
block terminates the chain, so a directive alone cannot guarantee that a
header survives to the client. `insistent` writes its headers when the
response is committed instead, which is after every other handler in the
chain has had its turn. A site can set the header to something else or
delete it, and the enforced value still wins.

The directory restriction runs the other way round, before the rest of the
chain. It rewrites the `root` variable that `file_server` and the `templates`
handler resolve their paths against, and refuses any request path that
resolves outside the allowed directories.

## Build

    ./build.sh

The image is built by `build.sh`, which derives the tag from `NOTICE` and
produces `<slug>:test`.

## Usage

```
insistent [<matcher>] {
	restrict_dir <root|absolute path>
	header <name> <value>
}
```

A single header may also be given inline, without a block:

```
insistent X-Frame-Options DENY
```

The directive is ordered before `header`, so it wraps the whole chain: the
directory restriction applies first, and the headers are applied last.

## What you can insist on

### Headers

Any response header, enforced at commit:

| Header | Value | Purpose |
|---|---|---|
| `X-Frame-Options` | `DENY` | no framing |
| `X-Content-Type-Options` | `nosniff` | no MIME sniffing |
| `Referrer-Policy` | `no-referrer` | no referrer leak |
| `Content-Security-Policy` | your policy | script/style sources |
| `Strict-Transport-Security` | `max-age=...` | HTTPS only |
| `Cross-Origin-Opener-Policy` | `same-origin` | process isolation |
| `Cross-Origin-Resource-Policy` | `same-origin` | no cross-origin reads |
| `Permissions-Policy` | `geolocation=()` | disable features |
| `X-Permitted-Cross-Domain-Policies` | `none` | no Flash policy |
| `Cache-Control` | `no-store` | nothing cached |

The enforced value overwrites anything a handler in the chain set or deleted,
so a site's own `header` directive cannot undo it.

### Directories

`restrict_dir` takes the literal `root`, or an absolute path. It may be given
more than once, and the request path must resolve inside **one of** them.

`root` is **not** implied. Listing directories replaces the default, so a site
that writes `restrict_dir /srv/shared` no longer serves its own root. When
`restrict_dir` is absent entirely, `root` is the only allowed directory.

A `restrict_dir` inside a handler cannot be broader than one already in
effect: the effective set is the intersection, so a nested restrict can only
narrow. If two restricts share no directory, nothing is served.

Order matters, because the **first** allowed directory becomes the document
root. With `restrict_dir root` followed by `restrict_dir /srv/shared`, the
root stays the site root and `/srv/shared` is only reachable through the
gate. Reverse the two and `/srv/shared` becomes the document root instead.

A relative path is rejected when the config is provisioned, not when a
request arrives. When no `root` directive is set, the site root is the
process working directory, which is `/srv/www` in the shipped image.

### Example

```
:80 {
	root * /srv/www
	insistent {
		header X-Frame-Options DENY
		header X-Content-Type-Options nosniff
	}
	header X-Frame-Options SAMEORIGIN
	file_server
}
```

Every response carries `X-Frame-Options: DENY`, even though the site's own
`header` directive sets `SAMEORIGIN`.

### Confining files

```
:80 {
	root * /srv/www
	insistent {
		restrict_dir root
		header X-Frame-Options DENY
	}
	file_server
}
```

A request for `/../secret.txt` resolves outside the root and gets a `404`,
with the enforced headers still applied. The restriction covers everything
that resolves a path through the root variable: `file_server`, `templates`
`include` and `readFile`, and `browse`.

The block response is written through the same wrapper as a normal response,
so the enforced headers are present on the `404` too. A path that does not
exist is judged lexically: inside the allowed directories it reaches the rest
of the chain, which answers its own `404`; outside them the gate answers.

### JSON

The module ID is `http.handlers.insistent`:

```json
{
  "handler": "insistent",
  "restrict_dirs": ["root", "/srv/shared"],
  "headers": [
    {"name": "X-Frame-Options", "value": "DENY"}
  ]
}
```

## Layout

- `insistent.go` — root file, blank-imports the package so `init()` runs
- `pkg/insistent/` — the handler and its tests
- `test/unit.sh` — gofmt, vet, and unit tests in the builder container
- `test/e2e.sh` — runs the image against `test/e2e/fixtures/`
- `www/` — shipped sample config

## Test

    sh test/unit.sh
    ./build.sh
    sh test/e2e.sh

`test/unit.sh` runs `gofmt -l .`, `go vet ./...`, and `go test` inside the
builder image; it never touches the host Go toolchain. `test/e2e.sh` starts
`<slug>:test` with each fixture's `Caddyfile` and document root, and compares
exact bytes with `curl`. It also checks that the image resolves the same Caddy
version as `go.mod`, that `caddy validate` rejects each broken fixture, and
that the shipped `www/Caddyfile` is accepted.

### Fixture layout

Each directory under `test/e2e/fixtures/` may hold:

| Path | Meaning |
|---|---|
| `Caddyfile` | the config the image loads, mounted at `/etc/caddy/Caddyfile` |
| `www/` | document root, mounted at `/srv/www` |
| `outside/` | optional second root, mounted at `/srv/outside` |
| `expected/` | files whose exact bytes must match the response |
| `expected_headers` | `Name: value` lines that must be present |
| `expected_status` | `<path> <code>` lines, fetched raw with `--path-as-is` |
| `broken.caddy` | a config `caddy validate` must reject |

### Fixtures

- `enforced` — block form; the enforced header beats the site's own `header`
- `inline` — inline `insistent <name> <value>` form
- `handled` — the enforced header survives a `handle` block, which terminates
  the chain and is the reason this plugin exists
- `rootvar` — `restrict_dir root` plus a template `include` outside the root
  renders `BLOCKED`, proving the root variable confines template reads; without
  the directive the same fixture serves the secret
- `restrict` — `restrict_dir root` still serves files
- `restrictblocked` — a traversal outside the root is refused by the gate
- `restrictmulti` — two allowed dirs, both reachable
- `restrictnarrow` — `root` is not implied; root's own index is no longer served

## Caveats

- A site that hardcodes `file_root <path>` in its `templates` block opts out of
  the directory restriction. The plugin cannot see that path.
- Symlinks are resolved, so a link inside an allowed directory that points
  outside is refused.
- `restrict_dir` governs file resolution, not every handler. A handler that
  reads files at provision time (caddy-graphql's policy files, caddy-sqlite's
  migrations) is unaffected, and a non-file endpoint such as `/graphql` stays
  reachable as long as `root` is among the allowed directories.

## License

MIT-T. See `LICENSE` and `NOTICE`.