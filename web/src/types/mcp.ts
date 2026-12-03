// Value of GET /api/mcp-setup: what the Settings → AI block shows about connecting an MCP client.
// It never holds a key: the key of a connection is an ordinary API key (POST /api/api-keys)
export interface McpSetup {
  url: string; // <APP_URL>/api/mcp
  connector_name: string; // proposed name of the claude.ai custom connector
  server_name: string; // proposed server name of the Claude Code setup command
}
