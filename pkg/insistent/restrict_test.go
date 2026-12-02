package insistent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
)

// dirFixture builds a temporary tree with an allowed directory, a file inside
// it, and a secret outside it, and returns the absolute paths.
func dirFixture(t *testing.T) (root, inside, outside string) {
	t.Helper()
	base := t.TempDir()
	root = filepath.Join(base, "srv")
	inside = filepath.Join(root, "pub")
	outside = filepath.Join(base, "secret.txt")

	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inside, "index.html"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, inside, outside
}

func TestWithin(t *testing.T) {
	cases := []struct {
		dir, target string
		want        bool
	}{
		{"/srv", "/srv", true},
		{"/srv", "/srv/pub", true},
		{"/srv", "/srv/pub/index.html", true},
		{"/srv", "/other", false},
		{"/srv", "/srv-other", false},
	}
	for _, c := range cases {
		if got := within(c.dir, c.target); got != c.want {
			t.Errorf("within(%q, %q) = %v, want %v", c.dir, c.target, got, c.want)
		}
	}
}

func TestPathAllowedInsideRoot(t *testing.T) {
	_, inside, _ := dirFixture(t)
	if !pathAllowed([]string{inside}, "/index.html") {
		t.Error("expected a path inside the allowed dir to be allowed")
	}
}

func TestPathAllowedRejectsTraversal(t *testing.T) {
	_, inside, _ := dirFixture(t)
	if pathAllowed([]string{inside}, "/../secret.txt") {
		t.Error("expected ../ traversal to be rejected")
	}
}

func TestServeRejectsEncodedTraversal(t *testing.T) {
	_, inside, _ := dirFixture(t)
	h := Handler{RestrictDirs: []string{inside}}

	// net/http decodes %2e%2e into .. before the handler runs, so the
	// encoded form must be rejected by the same check as a literal ../
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/%2e%2e/secret.txt", nil)
	if req.URL.Path != "/../secret.txt" {
		t.Fatalf("expected the path to arrive decoded, got %q", req.URL.Path)
	}
	if err := h.ServeHTTP(rec, req, caddyhttp.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		t.Error("the next handler must not run for an encoded traversal")
		return nil
	})); err != nil {
		t.Fatalf("ServeHTTP: %v", err)
	}
	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", rec.Code)
	}
}

func TestPathAllowedRejectsSiblingPrefix(t *testing.T) {
	_, inside, _ := dirFixture(t)
	// a sibling whose name merely starts with the allowed dir's name
	if pathAllowed([]string{inside}, "/../pub-evil/secret.txt") {
		t.Error("expected a sibling with a shared prefix to be rejected")
	}
}

func TestPathAllowedFollowsSymlinkEscape(t *testing.T) {
	_, inside, outside := dirFixture(t)
	link := filepath.Join(inside, "escape.txt")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if pathAllowed([]string{inside}, "/escape.txt") {
		t.Error("expected a symlink pointing outside to be rejected")
	}
}

func TestPathAllowedMultipleDirs(t *testing.T) {
	_, inside, _ := dirFixture(t)
	other := t.TempDir()
	if !pathAllowed([]string{inside, other}, "/index.html") {
		t.Error("expected a path inside the first dir to be allowed")
	}
}

func TestServeBlocksOutsidePath(t *testing.T) {
	_, inside, _ := dirFixture(t)
	h := Handler{RestrictDirs: []string{inside}}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/../secret.txt", nil)
	err := h.ServeHTTP(rec, req, caddyhttp.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		t.Error("the next handler must not run for a blocked path")
		return nil
	}))
	if err != nil {
		t.Fatalf("ServeHTTP: %v", err)
	}
	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", rec.Code)
	}
}

func TestServeAppliesHeadersToTheBlockResponse(t *testing.T) {
	_, inside, _ := dirFixture(t)
	h := Handler{
		RestrictDirs: []string{inside},
		Headers:      []Header{{Name: "X-Frame-Options", Value: "DENY"}},
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/../secret.txt", nil)
	if err := h.ServeHTTP(rec, req, caddyhttp.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		return nil
	})); err != nil {
		t.Fatalf("ServeHTTP: %v", err)
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("expected the enforced header on the 404, got %q", got)
	}
}

func TestServeSetsTheRootVar(t *testing.T) {
	_, inside, _ := dirFixture(t)
	h := Handler{RestrictDirs: []string{inside}}

	ctx := context.WithValue(context.Background(), caddyhttp.VarsCtxKey, map[string]any{"root": "/nowhere"})
	req := httptest.NewRequest(http.MethodGet, "/index.html", nil).WithContext(ctx)

	rec := httptest.NewRecorder()
	if err := h.ServeHTTP(rec, req, caddyhttp.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		if got := caddyhttp.GetVar(r.Context(), "root"); got != inside {
			t.Errorf("expected root var %q, got %v", inside, got)
		}
		return nil
	})); err != nil {
		t.Fatalf("ServeHTTP: %v", err)
	}
}

func TestProvisionRejectsRelativeDir(t *testing.T) {
	h := Handler{RestrictDirs: []string{"relative/path"}}
	if err := h.Provision(caddy.Context{}); err == nil {
		t.Error("expected a relative restrict_dir to be rejected")
	}
}

func TestProvisionAcceptsRootAndAbsolute(t *testing.T) {
	h := Handler{RestrictDirs: []string{rootDir, "/etc/shared"}}
	if err := h.Provision(caddy.Context{}); err != nil {
		t.Errorf("Provision: %v", err)
	}
}

// serveWithInherited runs h with an allow-list already in the request context,
// the way an outer insistent would have left it.
func serveWithInherited(t *testing.T, h Handler, inherited []string, urlPath string) *httptest.ResponseRecorder {
	t.Helper()
	ctx := context.WithValue(context.Background(), caddyhttp.VarsCtxKey, map[string]any{})
	ctx = context.WithValue(ctx, caddy.ReplacerCtxKey, nil)
	req := httptest.NewRequest(http.MethodGet, urlPath, nil).WithContext(ctx)
	caddyhttp.SetVar(ctx, allowedVar, inherited)

	rec := httptest.NewRecorder()
	if err := h.ServeHTTP(rec, req, caddyhttp.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		return nil
	})); err != nil {
		t.Fatalf("ServeHTTP: %v", err)
	}
	return rec
}

func TestNestedRestrictCannotBroaden(t *testing.T) {
	_, inside, _ := dirFixture(t)
	other := t.TempDir()

	// the outer restrict allows only inside; the inner one claims a wider set
	h := Handler{RestrictDirs: []string{inside, other}}
	rec := serveWithInherited(t, h, []string{inside}, "/index.html")
	if rec.Code != http.StatusOK {
		t.Errorf("expected the outer dir to stay allowed, got %d", rec.Code)
	}
}

func TestNestedRestrictCannotReachTheOuterDirsSibling(t *testing.T) {
	_, inside, _ := dirFixture(t)
	other := t.TempDir()

	// the inner restrict claims a dir the outer one does not allow
	h := Handler{RestrictDirs: []string{other}}
	rec := serveWithInherited(t, h, []string{inside}, "/index.html")
	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404 for a path outside the outer restrict, got %d", rec.Code)
	}
}

func TestNestedRestrictCanNarrow(t *testing.T) {
	_, inside, _ := dirFixture(t)
	sub := filepath.Join(inside, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	h := Handler{RestrictDirs: []string{sub}}
	rec := serveWithInherited(t, h, []string{inside}, "/index.html")
	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404 outside the narrowed dir, got %d", rec.Code)
	}
}

func TestDisjointRestrictsAllowNothing(t *testing.T) {
	_, inside, _ := dirFixture(t)
	other := t.TempDir()

	h := Handler{RestrictDirs: []string{other}}
	rec := serveWithInherited(t, h, []string{inside}, "/index.html")
	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404 when the restricts share no dir, got %d", rec.Code)
	}
}

func TestIntersect(t *testing.T) {
	got := intersect([]string{"/a", "/b", "/c"}, []string{"/c", "/a"})
	want := []string{"/a", "/c"}
	if len(got) != len(want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("expected %v, got %v", want, got)
		}
	}
}
