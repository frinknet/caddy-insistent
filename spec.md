# caddy-insistent — specification

Status: implemented. This file describes the behaviour the plugin has today,
which `README.md` documents for users. `BACKLOG.md` holds what is still
missing; nothing in this file is aspirational.

## Purpose

Caddy's `header` directive can be undone by a later handler, and a `handle`
block terminates the chain, so no single directive can promise that a header
reaches the client. `insistent` closes that gap in two directions:

- **Headers** are written when the response is committed, after every other
  handler in the chain has had its turn. A site can set a header to something
  else or delete it; the enforced value still wins.
- **Directories** are enforced before the rest of the chain, by rewriting the
  `root` variable that `file_server` and `templates` resolve paths against, and
  by refusing any request path that resolves outside the allowed set.

## Public surface

Module ID `http.handlers.insistent`. Caddyfile directive `insistent`, ordered
`Before "header"` so it wraps the whole chain.

```
insistent [<matcher>] {
	restrict_dir <root|absolute path>
	header <name> <value>
}
```

A single header may be given inline, with no block:

```
insistent X-Frame-Options DENY
```

Inline and block forms may be combined; the parser appends the inline header
after the block's. A directive with neither a header nor a `restrict_dir` is a
parse error, as is a `header` without exactly one value, a `restrict_dir`
without exactly one argument, and any unrecognized subdirective.

JSON:

```json
{
  "handler": "insistent",
  "restrict_dirs": ["root", "/srv/shared"],
  "headers": [{"name": "X-Frame-Options", "value": "DENY"}]
}
```

## Header enforcement

A `responseWriter` wraps the `http.ResponseWriter`. It applies every configured
header with `Header().Set` the first time the response is committed, which is
on the first `WriteHeader`, the first `Write`, or the first `Flush`, and again
after the chain returns for handlers that never write. `apply` is idempotent.
`Unwrap` exposes the underlying writer so `http.ResponseController` still
works. With no headers and no `restrict_dirs`, `ServeHTTP` is a pass-through
and no wrapper is allocated.

Any header name and value is allowed. There is no built-in list; the README
table is a set of common uses, not a restriction.

## Directory restriction

`restrict_dir` takes the literal `root` or an absolute path, may be repeated,
and is validated at provision time: anything else fails `Provision` with an
error naming the offending entry. There is no `Validate` method; provisioning
is the check.

Resolution happens per request, because the site root may itself be a
placeholder:

1. Read the current `{http.vars.root}` through the replacer, defaulting to
   `.` (the process working directory, `/srv/www` in the shipped image), and
   make it absolute.
2. Expand each entry: `root` becomes that absolute root, anything else is
   already absolute. With no `restrict_dir` at all, the result is the root
   alone. Listing directories **replaces** the default; `root` is not implied.
3. Intersect with the inherited set carried in the request variable
   `insistent.allowed`, so a nested `insistent` can only narrow. An empty
   intersection answers `404` immediately.
4. Store the effective set back into `insistent.allowed` and point `root` at
   the **first** entry. That entry is the document root, so ordering is
   significant: `restrict_dir root` then `restrict_dir /srv/shared` keeps the
   site root and makes `/srv/shared` reachable only through the gate;
   reversing them moves the document root to `/srv/shared`.
5. Resolve the request path against the first entry, `EvalSymlinks` it when
   that succeeds, and accept it when it lands at or under any entry. A
   rejected path answers `404` written directly through the wrapper, so the
   enforced headers are on the `404` too, and the rest of the chain does not
   run. A path that does not exist is judged lexically: inside the allowed
   directories it falls through to the chain, outside them the gate answers.

A relative request path that escapes (`/../secret.txt`, including the `%2e%2e`
form, which arrives already decoded) is rejected by the same check. A symlink
inside an allowed directory that points outside is refused. A sibling whose
name shares a prefix with an allowed directory is refused.

## Effects and limits

Confined: everything that resolves a path through the root variable —
`file_server`, `templates` `include` and `readFile`, `browse`.

Not confined: a handler that names a literal path (`file_root` in a `templates`
block) opts out, because the plugin cannot see that path; a handler that reads
files at provision time (caddy-graphql policy files, caddy-sqlite migrations);
and a non-file endpoint such as `/graphql`, which stays reachable as long as
`root` is among the allowed directories. The symlink check is
check-then-serve, so a link swapped in between is a TOCTOU window.

## Layout

- `insistent.go` — root file, blank-imports the package so `init()` runs
- `pkg/insistent/` — handler, parser, and tests
- `test/unit.sh` — gofmt, vet, and unit tests in the builder container
- `test/e2e.sh` — runs `<slug>:test` against `test/e2e/fixtures/`
- `www/` — shipped sample config

## Tests

Unit (`sh test/unit.sh`): header set, override, delete, write, flush,
idempotence, unwrap, pass-through; `within`, traversal (literal and encoded),
sibling prefix, symlink escape, multiple dirs; block response headers, root
var rewrite, provision rejection, nested narrow, disjoint intersection; every
parser form and error.

End to end (`sh test/e2e.sh`): fixtures `enforced`, `inline`, `handled`,
`rootvar`, `restrict`, `restrictblocked`, `restrictmulti`, `restrictnarrow`,
plus a broken-Caddyfile rejection per fixture that has one and acceptance of the
shipped `www/Caddyfile`. Exact-byte comparison, never substring.