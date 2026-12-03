import { McpSetup } from '@/types/mcp';

const isNonEmptyString = (value: unknown): value is string => typeof value === 'string' && value !== '';

class McpService {
  private getHeaders() {
    const token = sessionStorage.getItem('token');
    return {
      ...(token && { Authorization: `Bearer ${token}` }),
    };
  }

  // Read-only: the MCP URL and the proposed connection names. The error never carries the server's response text
  getSetup = async (): Promise<McpSetup> => {
    const response = await fetch('/api/mcp-setup', {
      headers: this.getHeaders(),
    });

    if (!response.ok) {
      throw new Error('Failed to load the MCP setup');
    }

    const data: Partial<McpSetup> | null = await response.json();
    // Guard against an unexpected body: the instructions must not show "undefined" as a URL or a name
    if (
      !data ||
      !isNonEmptyString(data.url) ||
      !isNonEmptyString(data.connector_name) ||
      !isNonEmptyString(data.server_name)
    ) {
      throw new Error('Failed to load the MCP setup');
    }

    return { url: data.url, connector_name: data.connector_name, server_name: data.server_name };
  };
}

export const mcpService = new McpService();
