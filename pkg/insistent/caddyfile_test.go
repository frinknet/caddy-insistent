package insistent

import (
	"testing"

	"github.com/caddyserver/caddy/v2/caddyconfig/caddyfile"
	"github.com/caddyserver/caddy/v2/caddyconfig/httpcaddyfile"
)

// parse runs the directive parser over input, the way the Caddyfile adapter
// would hand it a Helper.
func parse(input string) (*Handler, error) {
	h := httpcaddyfile.Helper{Dispenser: caddyfile.NewTestDispenser(input)}
	mw, err := parseArchetype(h)
	if err != nil {
		return nil, err
	}
	return mw.(*Handler), nil
}

func TestParseBlockForm(t *testing.T) {
	h, err := parse("insistent {\n\theader X-Frame-Options DENY\n\theader X-Content-Type-Options nosniff\n}")
	if err != nil {
		t.Fatalf("should parse: %v", err)
	}
	want := []Header{
		{Name: "X-Frame-Options", Value: "DENY"},
		{Name: "X-Content-Type-Options", Value: "nosniff"},
	}
	if len(h.Headers) != len(want) {
		t.Fatalf("expected %d headers, got %d: %+v", len(want), len(h.Headers), h.Headers)
	}
	for i, w := range want {
		if h.Headers[i] != w {
			t.Errorf("header %d: expected %+v, got %+v", i, w, h.Headers[i])
		}
	}
}

func TestParseInlineForm(t *testing.T) {
	h, err := parse("insistent X-Frame-Options DENY")
	if err != nil {
		t.Fatalf("should parse: %v", err)
	}
	if len(h.Headers) != 1 || h.Headers[0] != (Header{Name: "X-Frame-Options", Value: "DENY"}) {
		t.Errorf("expected one inline header, got %+v", h.Headers)
	}
}

func TestParseNoHeadersIsAnError(t *testing.T) {
	if _, err := parse("insistent"); err == nil {
		t.Error("expected an error when no headers are given")
	}
}

func TestParseHeaderWithoutValueIsAnError(t *testing.T) {
	if _, err := parse("insistent {\n\theader X-Frame-Options\n}"); err == nil {
		t.Error("expected an error when a header has no value")
	}
}

func TestParseHeaderWithTooManyValuesIsAnError(t *testing.T) {
	if _, err := parse("insistent {\n\theader X-Frame-Options DENY SAMEORIGIN\n}"); err == nil {
		t.Error("expected an error when a header has two values")
	}
}

func TestParseInlineWithTooManyValuesIsAnError(t *testing.T) {
	if _, err := parse("insistent X-Frame-Options DENY SAMEORIGIN"); err == nil {
		t.Error("expected an error when the inline form has two values")
	}
}

func TestParseRestrictDirWithoutArgIsAnError(t *testing.T) {
	if _, err := parse("insistent {\n\trestrict_dir\n}"); err == nil {
		t.Error("expected an error when restrict_dir has no argument")
	}
}

func TestParseRestrictDirWithTooManyArgsIsAnError(t *testing.T) {
	if _, err := parse("insistent {\n\trestrict_dir root /srv/shared\n}"); err == nil {
		t.Error("expected an error when restrict_dir has two arguments")
	}
}

// TestParseRestrictDirOnly covers the block form that carries no header at all,
// which is valid because restrict_dir alone is a directive.
func TestParseRestrictDirOnly(t *testing.T) {
	h, err := parse("insistent {\n\trestrict_dir root\n\trestrict_dir /srv/shared\n}")
	if err != nil {
		t.Fatalf("should parse: %v", err)
	}
	want := []string{rootDir, "/srv/shared"}
	if len(h.RestrictDirs) != len(want) {
		t.Fatalf("expected %d dirs, got %d: %+v", len(want), len(h.RestrictDirs), h.RestrictDirs)
	}
	for i, w := range want {
		if h.RestrictDirs[i] != w {
			t.Errorf("dir %d: expected %q, got %q", i, w, h.RestrictDirs[i])
		}
	}
	if len(h.Headers) != 0 {
		t.Errorf("expected no headers, got %+v", h.Headers)
	}
}

// TestParseInlineAloneIsTheOnlyInlineForm pins the other half of the documented
// order: a directive that has a block takes no inline header, so the inline
// form is exactly one header and there is no second value to append. This is
// the shape the shipped www/Caddyfile uses.
func TestParseInlineAloneIsTheOnlyInlineForm(t *testing.T) {
	h, err := parse("insistent X-Frame-Options SAMEORIGIN")
	if err != nil {
		t.Fatalf("should parse: %v", err)
	}
	want := []Header{{Name: "X-Frame-Options", Value: "SAMEORIGIN"}}
	if len(h.Headers) != len(want) {
		t.Fatalf("expected %d headers, got %d: %+v", len(want), len(h.Headers), h.Headers)
	}
	for i, w := range want {
		if h.Headers[i] != w {
			t.Errorf("header %d: expected %+v, got %+v", i, w, h.Headers[i])
		}
	}
	if len(h.RestrictDirs) != 0 {
		t.Errorf("expected no dirs, got %+v", h.RestrictDirs)
	}
}

func TestParseUnknownSubdirectiveIsAnError(t *testing.T) {
	if _, err := parse("insistent {\n\tbogus X Y\n}"); err == nil {
		t.Error("expected an error for an unrecognized subdirective")
	}
}
