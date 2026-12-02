package insistent

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
)

func serve(t *testing.T, h Handler, next caddyhttp.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if err := h.ServeHTTP(rec, req, next); err != nil {
		t.Fatalf("ServeHTTP: %v", err)
	}
	return rec
}

func TestEnforcedHeadersAreSet(t *testing.T) {
	h := Handler{Headers: []Header{
		{Name: "X-Frame-Options", Value: "DENY"},
		{Name: "X-Content-Type-Options", Value: "nosniff"},
	}}

	rec := serve(t, h, func(w http.ResponseWriter, r *http.Request) error {
		w.WriteHeader(http.StatusOK)
		return nil
	})

	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("expected X-Frame-Options DENY, got %q", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("expected X-Content-Type-Options nosniff, got %q", got)
	}
}

func TestEnforcedHeadersCannotBeOverridden(t *testing.T) {
	h := Handler{Headers: []Header{{Name: "X-Frame-Options", Value: "DENY"}}}

	rec := serve(t, h, func(w http.ResponseWriter, r *http.Request) error {
		// what a site's own header directive would do
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		return nil
	})

	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("expected the enforced header to win, got %q", got)
	}
}

func TestEnforcedHeadersCannotBeDeleted(t *testing.T) {
	h := Handler{Headers: []Header{{Name: "X-Content-Type-Options", Value: "nosniff"}}}

	rec := serve(t, h, func(w http.ResponseWriter, r *http.Request) error {
		w.Header().Del("X-Content-Type-Options")
		return nil
	})

	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("expected the enforced header to survive deletion, got %q", got)
	}
}

func TestEnforcedHeadersApplyToWrittenBodies(t *testing.T) {
	h := Handler{Headers: []Header{{Name: "X-Frame-Options", Value: "DENY"}}}

	// a handler that writes without calling WriteHeader first
	rec := serve(t, h, func(w http.ResponseWriter, r *http.Request) error {
		_, err := w.Write([]byte("body"))
		return err
	})

	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("expected the enforced header on an implicit 200, got %q", got)
	}
}

func TestNoHeadersIsAPassThrough(t *testing.T) {
	h := Handler{}

	rec := serve(t, h, func(w http.ResponseWriter, r *http.Request) error {
		w.Header().Set("X-Site", "yes")
		return nil
	})

	if got := rec.Header().Get("X-Site"); got != "yes" {
		t.Errorf("expected the site's header to pass through, got %q", got)
	}
}

func TestUnwrapExposesTheUnderlyingWriter(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &responseWriter{ResponseWriter: rec, headers: []Header{{Name: "X-A", Value: "b"}}}
	if w.Unwrap() != rec {
		t.Error("expected Unwrap to return the underlying writer")
	}
}

func TestFlushAppliesTheEnforcedHeaders(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &responseWriter{ResponseWriter: rec, headers: []Header{{Name: "X-Frame-Options", Value: "DENY"}}}

	w.Flush()

	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("expected the enforced header before the flush, got %q", got)
	}
	if !rec.Flushed {
		t.Error("expected the underlying writer to be flushed")
	}
}

func TestFlushDoesNotPanicWithoutAnUnderlyingFlusher(t *testing.T) {
	// a writer that does not implement http.Flusher
	w := &responseWriter{ResponseWriter: newPlainWriter(), headers: []Header{{Name: "X-A", Value: "b"}}}

	w.Flush()

	if got := w.Header().Get("X-A"); got != "b" {
		t.Errorf("expected the enforced header, got %q", got)
	}
}

func TestApplyIsIdempotent(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &responseWriter{ResponseWriter: rec, headers: []Header{{Name: "X-Frame-Options", Value: "DENY"}}}

	// the headers are applied as the response is committed, and every path
	// that commits calls apply, so it must be safe to call repeatedly
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write([]byte("body")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	w.Flush()

	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("expected the enforced header, got %q", got)
	}
}

func TestProvisionAcceptsAZeroContext(t *testing.T) {
	h := new(Handler)
	if err := h.Provision(caddy.Context{}); err != nil {
		t.Errorf("Provision: %v", err)
	}
	if h.logger == nil {
		t.Error("expected the logger to be set")
	}
}

// TestProvisionSetsTheLoggerOnly pins the one thing Provision does besides
// validation: it is the only place the logger is assigned.
func TestProvisionSetsTheLoggerOnly(t *testing.T) {
	h := new(Handler)
	if h.logger != nil {
		t.Fatal("expected a fresh handler to have no logger")
	}
	if err := h.Provision(caddy.Context{}); err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if h.logger == nil {
		t.Error("expected Provision to set the logger")
	}
}

// plainWriter is an http.ResponseWriter that is not an http.Flusher.
type plainWriter struct{ header http.Header }

func newPlainWriter() plainWriter { return plainWriter{header: make(http.Header)} }

func (p plainWriter) Header() http.Header         { return p.header }
func (p plainWriter) Write(b []byte) (int, error) { return len(b), nil }
func (p plainWriter) WriteHeader(int)             {}
