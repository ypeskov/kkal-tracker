package mcpserver

import (
	"net/http"
	"strings"

	"github.com/labstack/echo/v5"
)

const (
	// EndpointPath is the path of the MCP endpoint
	EndpointPath = "/api/mcp"

	connectorName    = "Kkal Tracker"
	connectorNameDev = "Kkal Tracker DEV"
)

// SetupResponse is what the Settings → AI block shows about connecting a client. It has nothing to do with keys:
// the key of a connection is an ordinary API key, created by POST /api/api-keys.
type SetupResponse struct {
	// URL is the address a client connects to
	URL string `json:"url"`
	// ConnectorName is the proposed name of a claude.ai custom connector; the user types it into Claude's dialog
	ConnectorName string `json:"connector_name"`
	// ServerName is the proposed server name of the Claude Code setup command
	ServerName string `json:"server_name"`
}

// SetupHandler answers how to connect an MCP client to this server
type SetupHandler struct {
	response SetupResponse
}

// NewSetupHandler builds the answer once: it depends on the configuration only
func NewSetupHandler(appURL string, development bool) *SetupHandler {
	response := SetupResponse{
		URL:           strings.TrimRight(appURL, "/") + EndpointPath,
		ConnectorName: connectorName,
		ServerName:    serverName,
	}
	if development {
		// The name of the connection is the prefix of the skill and of the tools in a client: it tells the
		// development server from the production one
		response.ConnectorName, response.ServerName = connectorNameDev, serverNameDev
	}
	return &SetupHandler{response: response}
}

// RegisterRoutes registers the setup route; the group must require a session
func (h *SetupHandler) RegisterRoutes(g *echo.Group) {
	g.GET("/mcp-setup", h.GetSetup)
}

// GetSetup returns the MCP URL and the proposed names. It reads nothing and writes nothing.
func (h *SetupHandler) GetSetup(c *echo.Context) error {
	return c.JSON(http.StatusOK, h.response)
}
