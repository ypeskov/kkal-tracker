package static

import (
	"net/http"
	"testing"
	"testing/fstest"
)

// The frontend answers GET and HEAD outside /api; every other request is left to the router
func TestSkipFrontend(t *testing.T) {
	files := fstest.MapFS{
		"index.html":               {Data: []byte("<html>")},
		"assets/app.js":            {Data: []byte("x")},
		".well-known/security.txt": {Data: []byte("x")},
	}
	tests := []struct {
		method, path string
		skip         bool
	}{
		// Pages and files of the frontend, as before
		{http.MethodGet, "/", false},
		{http.MethodGet, "/register", false},
		{http.MethodHead, "/register", false},
		{http.MethodGet, "/reports", false},
		{http.MethodGet, "/activate/some-token", false},
		{http.MethodGet, "/assets/app.js", false},
		{http.MethodHead, "/assets/app.js", false},
		{http.MethodGet, "/apix", false},
		{http.MethodGet, "/.well-known/security.txt", false},
		// The API, with every method
		{http.MethodGet, "/api", true},
		{http.MethodGet, "/api/unknown", true},
		{http.MethodPost, "/api/mcp", true},
		// Any other method: no page and no file
		{http.MethodPost, "/register", true},
		{http.MethodPost, "/authorize", true},
		{http.MethodPost, "/token", true},
		{http.MethodPut, "/", true},
		{http.MethodDelete, "/reports", true},
		{http.MethodPatch, "/register", true},
		{http.MethodOptions, "/register", true},
		{http.MethodPost, "/assets/app.js", true},
		{http.MethodPost, "/.well-known/security.txt", true},
		{"PROPFIND", "/", true},
		// Well-known paths without a file
		{http.MethodGet, "/.well-known/oauth-protected-resource", true},
		{http.MethodHead, "/.well-known/openid-configuration", true},
	}
	for _, tt := range tests {
		if got := skipFrontend(tt.method, tt.path, files); got != tt.skip {
			t.Errorf("skipFrontend(%s %s) = %v, want %v", tt.method, tt.path, got, tt.skip)
		}
	}
}

// A real file below /.well-known/ is still served; everything else there is "no such file"
func TestIsFile(t *testing.T) {
	files := fstest.MapFS{
		"index.html":               {Data: []byte("<html>")},
		".well-known/security.txt": {Data: []byte("Contact: mailto:security@example.com")},
		"assets/app.js":            {Data: []byte("x")},
	}
	for name, want := range map[string]bool{
		".well-known/security.txt":             true,
		"index.html":                           true,
		".well-known":                          false, // a directory
		".well-known/":                         false,
		".well-known/oauth-protected-resource": false,
		".well-known/../index.html":            false, // not a clean path: never resolved
		"/index.html":                          false,
		"":                                     false,
		".well-known/security.txt/":            false,
		".well-known/oauth-authorization-server/api/mcp": false,
	} {
		if got := isFile(files, name); got != want {
			t.Errorf("isFile(%q) = %v, want %v", name, got, want)
		}
	}
}
