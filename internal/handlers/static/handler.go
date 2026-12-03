package static

import (
	"embed"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"
)

// wellKnownPrefix is the path prefix of well-known URIs (RFC 8615)
const wellKnownPrefix = "/.well-known/"

type Handler struct {
	staticFiles embed.FS
	logger      *slog.Logger
}

func New(staticFiles embed.FS, logger *slog.Logger) *Handler {
	return &Handler{
		staticFiles: staticFiles,
		logger:      logger.With("handler", "static"),
	}
}

func (h *Handler) RegisterRoutes(e *echo.Echo) {
	h.logger.Debug("RegisterRoutes called - setting up static file serving")

	// Get the embedded filesystem for dist
	distFS, err := fs.Sub(h.staticFiles, "dist")
	if err != nil {
		h.logger.Error("Failed to create dist filesystem", "error", err)
		panic(err)
	}

	// Serve built frontend files from the embedded filesystem, with SPA fallback:
	// index.html is served for any path that matches neither a file nor a route.
	// There must be no catch-all static route next to this middleware: the fallback
	// is applied only to router-level 404s, so that API 404 responses stay untouched.
	// API paths skip the middleware altogether: an API client that calls a missing endpoint
	// or uses a wrong method must get an error, never the index page with status 200.
	// The same holds for every method but GET and HEAD, and for /.well-known/ (skipFrontend).
	e.Use(middleware.StaticWithConfig(middleware.StaticConfig{
		Skipper: func(c *echo.Context) bool {
			return skipFrontend(c.Request().Method, c.Request().URL.Path, distFS)
		},
		Filesystem: distFS,
		HTML5:      true,
		Browse:     false,
	}))

	h.logger.Debug("Static file serving configured successfully")
}

// skipFrontend reports whether a request is none of the frontend's business: it then gets what the router answers
// (the 404 of a path without a route), never a file or the index page.
func skipFrontend(method, path string, distFS fs.FS) bool {
	if path == "/api" || strings.HasPrefix(path, "/api/") {
		return true
	}
	// The frontend is read with GET and HEAD only; everything it sends goes to /api. Another method on one of its
	// paths is a client looking for an endpoint, e.g. an MCP client trying the OAuth fallbacks POST /register and
	// POST /token: the index page with status 200 would read as "the endpoint exists".
	if method != http.MethodGet && method != http.MethodHead {
		return true
	}
	// /.well-known/ is where clients look for machine-readable metadata, e.g. MCP clients for OAuth
	// (/.well-known/oauth-protected-resource). The index page with status 200 there reads as "this
	// server has it", so a path without a real file gets the router's 404 instead of the SPA fallback.
	return strings.HasPrefix(path, wellKnownPrefix) && !isFile(distFS, strings.TrimPrefix(path, "/"))
}

// isFile reports whether name is a regular file of the filesystem
func isFile(filesystem fs.FS, name string) bool {
	if !fs.ValidPath(name) {
		return false
	}
	info, err := fs.Stat(filesystem, name)
	return err == nil && info.Mode().IsRegular()
}
