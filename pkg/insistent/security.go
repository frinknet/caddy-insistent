// Package insistent enforces response headers that a site cannot remove, and
// confines the files a site can serve to a set of allowed directories.
//
// Caddy's header directive can be undone by a later handler, and a handle
// block terminates the chain, so a directive alone cannot guarantee that a
// header survives. This handler writes the headers when the response is
// committed instead, which is after every other handler has run.
//
// The directory restriction works the other way round: it runs before the
// rest of the chain and rewrites the root variable that file_server and the
// templates handler resolve their paths against, so both are confined to the
// allowed directories.
package insistent

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig/httpcaddyfile"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
	"go.uber.org/zap"
)

// rootDir is the restrict_dir entry that stands for the site's own root.
const rootDir = "root"

// allowedVar carries the effective allow-list down the chain, so that a
// restrict inside a handler cannot be broader than one already in effect.
const allowedVar = "insistent.allowed"

func init() {
	caddy.RegisterModule(Handler{})
	httpcaddyfile.RegisterHandlerDirective("insistent", parseArchetype)
	// wrap the whole chain, so the headers are applied after any handler a
	// site defines has had its turn
	httpcaddyfile.RegisterDirectiveOrder("insistent", httpcaddyfile.Before, "header")
}

// Header is a response header that is enforced.
type Header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Handler sets its headers when the response is committed, which makes them
// impossible for a site to override or delete, and confines the files the
// site serves to RestrictDirs.
type Handler struct {
	Headers []Header `json:"headers,omitempty"`
	// RestrictDirs is the set of directories a request path must resolve
	// inside. Each entry is either "root" or an absolute path. When empty,
	// the site's root is the only allowed directory.
	RestrictDirs []string `json:"restrict_dirs,omitempty"`

	logger *zap.Logger
}

// CaddyModule returns the Caddy module information.
func (Handler) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{
		ID:  "http.handlers.insistent",
		New: func() caddy.Module { return new(Handler) },
	}
}

// Provision provisions h.
func (h *Handler) Provision(ctx caddy.Context) error {
	h.logger = ctx.Logger()
	for _, dir := range h.RestrictDirs {
		if dir != rootDir && !filepath.IsAbs(dir) {
			return fmt.Errorf("insistent: restrict_dir %q must be %q or an absolute path", dir, rootDir)
		}
	}
	return nil
}

// ServeHTTP implements caddyhttp.MiddlewareHandler.
func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request, next caddyhttp.Handler) error {
	if len(h.Headers) == 0 && len(h.RestrictDirs) == 0 {
		return next.ServeHTTP(w, r)
	}

	writer := &responseWriter{ResponseWriter: w, headers: h.Headers}
	err := h.serve(writer, r, next)

	// a handler that only removes headers never writes, so make sure the
	// enforced ones are applied even then
	writer.apply()

	return err
}

// serve applies the directory restriction and then runs the rest of the
// chain. The restriction is applied before the chain so that file_server and
// the templates handler resolve their paths against the allowed directory.
func (h Handler) serve(w http.ResponseWriter, r *http.Request, next caddyhttp.Handler) error {
	if len(h.RestrictDirs) == 0 {
		return next.ServeHTTP(w, r)
	}

	allowed, err := h.allowedDirs(r)
	if err != nil {
		return caddyhttp.Error(http.StatusNotFound, err)
	}

	// a restrict inside a handler cannot be broader than one already in
	// effect, so the effective set is the intersection with the inherited one
	if inherited, ok := caddyhttp.GetVar(r.Context(), allowedVar).([]string); ok {
		allowed = intersect(allowed, inherited)
	}
	if len(allowed) == 0 {
		// the two restricts share no directory, so nothing is servable
		w.WriteHeader(http.StatusNotFound)
		return nil
	}
	caddyhttp.SetVar(r.Context(), allowedVar, allowed)

	// file_server and templates both resolve {http.vars.root} per request, so
	// pointing it at the first allowed directory confines both
	caddyhttp.SetVar(r.Context(), "root", allowed[0])

	if !pathAllowed(allowed, r.URL.Path) {
		// written directly rather than returned as an error, so that the
		// enforced headers are applied to the 404 as well
		w.WriteHeader(http.StatusNotFound)
		return nil
	}

	return next.ServeHTTP(w, r)
}

// allowedDirs resolves the configured entries into absolute directories. The
// site's root is read per request, because it may itself be a placeholder.
func (h Handler) allowedDirs(r *http.Request) ([]string, error) {
	root := "."
	if repl, ok := r.Context().Value(caddy.ReplacerCtxKey).(*caddy.Replacer); ok && repl != nil {
		root = repl.ReplaceAll("{http.vars.root}", ".")
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}

	dirs := make([]string, 0, len(h.RestrictDirs))
	if len(h.RestrictDirs) == 0 {
		return append(dirs, rootAbs), nil
	}
	for _, dir := range h.RestrictDirs {
		if dir == rootDir {
			dirs = append(dirs, rootAbs)
			continue
		}
		dirs = append(dirs, dir)
	}
	return dirs, nil
}

// pathAllowed reports whether urlPath, resolved against the first allowed
// directory, lands inside any of them. Symlinks are resolved so that a link
// inside an allowed directory cannot be used to reach outside it.
func pathAllowed(allowed []string, urlPath string) bool {
	root := allowed[0]
	target := filepath.Clean(filepath.Join(root, filepath.FromSlash(urlPath)))
	if resolved, err := filepath.EvalSymlinks(target); err == nil {
		target = resolved
	}
	for _, dir := range allowed {
		if within(dir, target) {
			return true
		}
	}
	return false
}

// intersect returns the entries of a that are also in b, keeping a's order.
func intersect(a, b []string) []string {
	out := make([]string, 0, len(a))
	for _, dir := range a {
		for _, other := range b {
			if dir == other {
				out = append(out, dir)
				break
			}
		}
	}
	return out
}

// within reports whether target is dir or lies underneath it.
func within(dir, target string) bool {
	rel, err := filepath.Rel(dir, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// responseWriter applies the headers as the response is committed, so that
// they overwrite anything a handler in the chain has set or deleted.
type responseWriter struct {
	http.ResponseWriter
	headers []Header
	applied bool
}

func (w *responseWriter) apply() {
	if w.applied {
		return
	}
	w.applied = true
	for _, header := range w.headers {
		w.Header().Set(header.Name, header.Value)
	}
}

func (w *responseWriter) WriteHeader(status int) {
	w.apply()
	w.ResponseWriter.WriteHeader(status)
}

func (w *responseWriter) Write(body []byte) (int, error) {
	w.apply()
	return w.ResponseWriter.Write(body)
}

// Flush implements http.Flusher.
func (w *responseWriter) Flush() {
	w.apply()
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Unwrap returns the underlying writer, for http.ResponseController.
func (w *responseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// parseArchetype sets up the handler from Archetype tokens. Syntax:
//
//	insistent [<matcher>] {
//	    restrict_dir <root|absolute path>
//	    header <name> <value>
//	}
func parseArchetype(h httpcaddyfile.Helper) (caddyhttp.MiddlewareHandler, error) {
	h.Next() // consume directive name
	handler := new(Handler)

	for h.NextBlock(0) {
		switch h.Val() {
		case "restrict_dir":
			if !h.NextArg() {
				return nil, h.ArgErr()
			}
			dir := h.Val()
			if h.NextArg() {
				return nil, h.ArgErr()
			}
			handler.RestrictDirs = append(handler.RestrictDirs, dir)
		case "header":
			if !h.NextArg() {
				return nil, h.ArgErr()
			}
			name := h.Val()
			args := h.RemainingArgs()
			if len(args) != 1 {
				return nil, h.ArgErr()
			}
			handler.Headers = append(handler.Headers, Header{Name: name, Value: args[0]})
		default:
			return nil, h.Errf("unrecognized subdirective %s", h.Val())
		}
	}

	// a single header may also be given inline
	if h.NextArg() {
		name := h.Val()
		args := h.RemainingArgs()
		if len(args) != 1 {
			return nil, h.ArgErr()
		}
		handler.Headers = append(handler.Headers, Header{Name: name, Value: args[0]})
	}

	if len(handler.Headers) == 0 && len(handler.RestrictDirs) == 0 {
		return nil, h.Err("no headers to enforce and no directories to restrict")
	}
	return handler, nil
}

// Interface guards
var (
	_ caddy.Provisioner           = (*Handler)(nil)
	_ caddyhttp.MiddlewareHandler = (*Handler)(nil)

	// Provision is the only check: there is deliberately no Validate method,
	// so a bad restrict_dir fails at provision time and nowhere else.
	_ interface{ Provision(caddy.Context) error } = (*Handler)(nil)
)
