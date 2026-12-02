// Package insistent registers the Caddy insistent handler, which enforces
// response headers that a site cannot remove. It is imported for its side
// effects so the module init() functions run in an xcaddy build.
package insistent

import (
	_ "github.com/frinknet/caddy-insistent/pkg/insistent"
)
