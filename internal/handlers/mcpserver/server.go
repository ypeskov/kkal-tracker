// Package mcpserver serves the tracker to MCP clients (a claude.ai custom connector, Claude Code) at /api/mcp:
// tools that mirror the /api/v1 surface and the agent skill itself through the "Skills over MCP" extension.
//
// The transport is the SDK's Streamable HTTP handler in stateless mode: every request stands alone, nothing is
// kept between requests and no response stream outlives its request. The route is mounted behind the API key
// check; the user of the key reaches the tools through the request context.
package mcpserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"time"

	calorieservice "ypeskov/kkal-tracker/internal/services/calorie"
	ingredientservice "ypeskov/kkal-tracker/internal/services/ingredient"
	metricsservice "ypeskov/kkal-tracker/internal/services/metrics"
	profileservice "ypeskov/kkal-tracker/internal/services/profile"
	reportsservice "ypeskov/kkal-tracker/internal/services/reports"
	totalsservice "ypeskov/kkal-tracker/internal/services/totals"
	weightservice "ypeskov/kkal-tracker/internal/services/weight"
	"ypeskov/kkal-tracker/internal/skill"

	"github.com/labstack/echo/v5"
	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// DefaultMaxResultBytes is the cap of the text of one tool result. A claude.ai connector cuts a result at about
	// 150,000 characters; the cap is counted in bytes of UTF-8, which is never less than the number of characters,
	// so a list of Cyrillic names (two bytes per letter) is not undercounted.
	DefaultMaxResultBytes = 100_000

	// The skill must stay loadable by Claude Code: SKILL.md under 100 KB
	maxSkillBytes = 100_000

	// DevMarker prefixes everything a development server tells a client, so that a client without the skill can
	// still tell the instances apart
	DevMarker = "[DEV] "

	serverName    = "kkal-tracker"
	serverNameDev = "kkal-tracker-dev"
	serverTitle   = "Kkal Tracker"

	// methodSubscriptionsListen keeps a response stream open until the client cancels it. Nothing here is
	// subscribable, and the server timeouts are sized for requests that end with their answer.
	methodSubscriptionsListen = "subscriptions/listen"

	unavailableMessage = "MCP server is unavailable"
	batchMessage       = "JSON-RPC batches are not supported"
)

// Services are the application services the tools call; the tools never go through the HTTP routes
type Services struct {
	Calories    calorieservice.Servicer
	Ingredients ingredientservice.Servicer
	Weights     weightservice.Servicer
	Profile     profileservice.Servicer
	Metrics     metricsservice.Servicer
	Reports     reportsservice.Servicer
	Totals      totalsservice.Servicer
}

// Options configure the server
type Options struct {
	// Development marks everything the server tells a client with DevMarker and serves the DEV skill
	Development bool
	// MaxResultBytes is the cap of one tool result; 0 means DefaultMaxResultBytes
	MaxResultBytes int
	// MaxRequestBodyBytes limits a request body; it must not be looser than the body limit of the HTTP server
	MaxRequestBodyBytes int64
	// PublicURL is the public address of the application (APP_URL). Its host is the one Host header, besides
	// localhost, that a request arriving over loopback may carry: see hostAllowed
	PublicURL string
	// Source is the skill template; the zero value means the embedded one
	Source skill.Source
	// Operations is the table of tool names; nil means skill.Operations
	Operations []skill.Operation
	// Now is the clock of the date defaults; nil means time.Now
	Now func() time.Time
}

// Handler is the MCP endpoint
type Handler struct {
	services       Services
	development    bool
	maxResultBytes int
	now            func() time.Time
	logger         *slog.Logger
	// publicHost is the host name of the public address, without a port and in lower case
	publicHost string

	operations   []skill.Operation
	limits       limits
	instructions string
	skill        *skill.MCPSkill
	server       *mcp.Server
	http         http.Handler
}

type userIDKey struct{}

// New builds the MCP server: the tools of the operation table, the skill and the instructions. An error means the
// endpoint cannot be served; the caller keeps the rest of the application running (see Unavailable).
func New(services Services, options Options, logger *slog.Logger) (handler *Handler, err error) {
	// The SDK panics on a tool it cannot register (e.g. a schema it cannot infer)
	defer func() {
		if recovered := recover(); recovered != nil {
			handler, err = nil, fmt.Errorf("build MCP server: %v", recovered)
		}
	}()

	h := &Handler{
		services:       services,
		development:    options.Development,
		maxResultBytes: options.MaxResultBytes,
		now:            options.Now,
		logger:         logger.With("handler", "mcp"),
		operations:     options.Operations,
	}
	if h.maxResultBytes == 0 {
		h.maxResultBytes = DefaultMaxResultBytes
	}
	if public, err := url.Parse(options.PublicURL); err == nil {
		h.publicHost = strings.ToLower(public.Hostname())
	}
	if h.now == nil {
		h.now = time.Now
	}
	if h.operations == nil {
		h.operations = skill.Operations
	}
	source := options.Source
	if source == (skill.Source{}) {
		source = skill.Embedded()
	}

	if h.limits, err = readLimits(); err != nil {
		return nil, err
	}
	if h.skill, err = skill.RenderMCP(source, h.operations, h.development); err != nil {
		return nil, fmt.Errorf("render the skill: %w", err)
	}
	if len(h.skill.Content) >= maxSkillBytes {
		return nil, fmt.Errorf("the rendered skill has %d bytes, the limit is %d", len(h.skill.Content), maxSkillBytes)
	}
	if h.instructions, err = h.buildInstructions(); err != nil {
		return nil, err
	}

	// Only what the server really does: no list-change notifications, no subscriptions, no logging to the client
	capabilities := &mcp.ServerCapabilities{
		Tools:     &mcp.ToolCapabilities{},
		Resources: &mcp.ResourceCapabilities{},
	}
	capabilities.AddExtension(skills.ExtensionID, nil)

	implementation := &mcp.Implementation{Name: serverName, Title: serverTitle, Version: h.skill.Version}
	if h.development {
		implementation.Name, implementation.Title = serverNameDev, DevMarker+serverTitle
	}
	h.server = mcp.NewServer(implementation, &mcp.ServerOptions{
		Instructions: h.instructions,
		Capabilities: capabilities,
		Logger:       sdkLogger(h.logger),
	})
	h.server.AddReceivingMiddleware(h.guard)

	if err := h.registerTools(); err != nil {
		return nil, err
	}
	if err := h.registerSkill(); err != nil {
		return nil, err
	}

	h.http = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return h.server }, &mcp.StreamableHTTPOptions{
		Stateless: true,
		// One JSON answer per request: no event stream stays open
		JSONResponse:        true,
		MaxRequestBodyBytes: options.MaxRequestBodyBytes,
		// The SDK's own check of the Host header refuses every Host that is not localhost on a loopback
		// connection, and with it a reverse proxy on the same machine that passes the public Host on (the
		// development server runs behind one). hostAllowed is the same check with the public host admitted.
		DisableLocalhostProtection: true,
		Logger:                     sdkLogger(h.logger),
	})
	return h, nil
}

// Instructions returns the instructions of the initialize result
func (h *Handler) Instructions() string {
	return h.instructions
}

// Serve passes an authenticated request to the MCP server. The API key middleware has set user_id; it travels to
// the tools in the request context. The key itself stops here: the SDK hands the request headers to every handler
// and may log them, so they are removed from the request it gets.
func (h *Handler) Serve(c *echo.Context) error {
	userID, ok := c.Get("user_id").(int)
	if !ok {
		h.logger.Error("MCP request without an authenticated user", "path", c.Path())
		return echo.NewHTTPError(http.StatusInternalServerError, "Internal server error")
	}

	request := c.Request()
	if !h.hostAllowed(request) {
		h.logger.Warn("MCP request with an unexpected Host header over loopback", "host", request.Host, "user_id", userID)
		return echo.NewHTTPError(http.StatusForbidden, "Forbidden")
	}
	body, err := readSingleMessage(request)
	if err != nil {
		return err
	}
	forwarded := request.Clone(context.WithValue(request.Context(), userIDKey{}, userID))
	forwarded.Body = io.NopCloser(bytes.NewReader(body))
	forwarded.ContentLength = int64(len(body))
	forwarded.Header.Del("X-API-Key")
	forwarded.Header.Del(echo.HeaderAuthorization)
	forwarded.Header.Del(echo.HeaderCookie)

	h.http.ServeHTTP(c.Response(), forwarded)
	return nil
}

// readSingleMessage reads the request body and refuses a JSON-RPC batch (a JSON array). The SDK runs every call
// of a batch for clients of the old protocol revisions, inside one HTTP request: the rate limit counts requests and
// the result cap holds per call, so a batch would get around both. No supported client sends one.
func readSingleMessage(request *http.Request) ([]byte, error) {
	if request.Body == nil {
		return nil, nil
	}
	body, err := io.ReadAll(request.Body)
	if err != nil {
		// The body limit of the HTTP server answers with its own status (413)
		var status echo.HTTPStatusCoder
		if errors.As(err, &status) {
			return nil, err
		}
		return nil, echo.NewHTTPError(http.StatusBadRequest, "Invalid request body")
	}
	if trimmed := bytes.TrimLeft(body, " \t\r\n"); len(trimmed) > 0 && trimmed[0] == '[' {
		return nil, echo.NewHTTPError(http.StatusBadRequest, batchMessage)
	}
	return body, nil
}

// Unavailable answers every request when the MCP server could not be built at startup: the web application and
// /api/v1 keep running, and an MCP client gets a clear error after the key check instead of a missing route
func Unavailable(c *echo.Context) error {
	return echo.NewHTTPError(http.StatusServiceUnavailable, unavailableMessage)
}

// NotFound answers the paths below the endpoint: none exists. MCP clients probe some of them for OAuth metadata
// (e.g. /api/mcp/.well-known/openid-configuration) and must find nothing.
func NotFound(c *echo.Context) error {
	return echo.ErrNotFound
}

// hostAllowed is the protection against DNS rebinding of the MCP specification for servers reachable on localhost:
// a request that arrives over a loopback connection must name localhost in its Host header, otherwise a web page
// could have made a browser send it. One more host is accepted: the public host of the application, which a
// reverse proxy on the same machine passes on. Requests over other connections are not restricted, as in the SDK.
func (h *Handler) hostAllowed(request *http.Request) bool {
	local, ok := request.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok || local == nil || !isLoopback(local.String()) {
		return true
	}
	return isLoopback(request.Host) || (h.publicHost != "" && hostName(request.Host) == h.publicHost)
}

// hostName returns the host of "host" or "host:port", in lower case
func hostName(hostPort string) string {
	host, _, err := net.SplitHostPort(hostPort)
	if err != nil {
		host = hostPort
	}
	return strings.ToLower(strings.Trim(host, "[]"))
}

// isLoopback reports whether an address or a Host header names this machine: localhost or a loopback IP
func isLoopback(hostPort string) bool {
	host := hostName(hostPort)
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func userIDFrom(ctx context.Context) (int, bool) {
	userID, ok := ctx.Value(userIDKey{}).(int)
	return userID, ok && userID > 0
}

// guard wraps every MCP method. The SDK runs handlers on its own goroutines, outside the recover middleware of
// the HTTP server, so a panic here would end the process: it is turned into a generic error.
func (h *Handler) guard(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, request mcp.Request) (result mcp.Result, err error) {
		defer func() {
			if recovered := recover(); recovered != nil {
				userID, _ := userIDFrom(ctx)
				h.logger.Error("Panic in an MCP handler", "method", method, "panic", fmt.Sprint(recovered), "user_id", userID,
					"stack", string(debug.Stack()))
				result, err = nil, errors.New("internal error")
			}
		}()

		if method == methodSubscriptionsListen {
			return nil, errors.New("subscriptions are not supported")
		}
		return next(ctx, method, request)
	}
}

// registerSkill serves SKILL.md as a resource and lists it through the skills extension. The digest and the size
// are those of the bytes the resource returns.
func (h *Handler) registerSkill() error {
	content := h.skill.Content
	text := string(content)

	h.server.AddResource(&mcp.Resource{
		URI:         skill.MCPSkillURI,
		Name:        h.skill.Name,
		Title:       h.marked("Kkal Tracker skill"),
		Description: h.skill.Description,
		MIMEType:    "text/markdown",
		Size:        int64(len(content)),
	}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
			URI: skill.MCPSkillURI, MIMEType: "text/markdown", Text: text,
		}}}, nil
	})

	return skills.Add(h.server, []*skills.Skill{{
		URI:         skill.MCPSkillURI,
		Frontmatter: skills.Frontmatter{"name": h.skill.Name, "description": h.skill.Description},
		Resources: skills.StaticResources(&skills.Resource{
			URI:    skill.MCPSkillURI,
			Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(content)),
			Size:   int64(len(content)),
		}),
	}}, nil)
}

// marked prefixes text with the DEV marker on a development server
func (h *Handler) marked(text string) string {
	if h.development {
		return DevMarker + text
	}
	return text
}
