package mcpserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	dayLayout = "2006-01-02"

	// genericFailure answers a failure that has no better safe message
	genericFailure = "Internal error, nothing more is known. Check the current state before trying again"
)

// A tool result is text only, sent once: the JSON of the matching /api/v1 answer, a table or a confirmation line.
// No tool declares an output schema, so the SDK adds no structured copy of the same data.

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

// errorResult is a tool error: the client's model reads the message and can act on it
func errorResult(message string) *mcp.CallToolResult {
	result := textResult(message)
	result.IsError = true
	return result
}

// encodeJSON is compact JSON without HTML escaping: food names stay readable and cost no extra characters
func encodeJSON(value any) (string, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return "", err
	}
	return strings.TrimSuffix(out.String(), "\n"), nil
}

// resultSize is the size the cap is compared with: the bytes of the result text
func resultSize(result *mcp.CallToolResult) int {
	size := 0
	for _, content := range result.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			size += len(text.Text)
		}
	}
	return size
}

// parseDay accepts only a calendar date written as YYYY-MM-DD
func parseDay(argument, value string) (time.Time, error) {
	day, err := time.Parse(dayLayout, value)
	if err != nil || len(value) != len(dayLayout) || day.Format(dayLayout) != value {
		return time.Time{}, fmt.Errorf("invalid %s %q: expected a calendar date as YYYY-MM-DD", argument, value)
	}
	return day, nil
}

// optionalDay checks a date argument that may be absent; an empty string counts as absent
func optionalDay(argument string, value *string) (day string, set bool, err error) {
	if value == nil || *value == "" {
		return "", false, nil
	}
	if _, err := parseDay(argument, *value); err != nil {
		return "", false, err
	}
	return *value, true, nil
}

// parseMealDatetime accepts RFC 3339, like the /api/v1 routes; an empty value means "not sent"
func parseMealDatetime(value *string) (*time.Time, error) {
	if value == nil || *value == "" {
		return nil, nil
	}
	parsed, err := time.Parse(time.RFC3339, *value)
	if err != nil {
		return nil, fmt.Errorf("invalid meal_datetime %q: expected RFC 3339 with a UTC offset, e.g. 2026-10-02T13:30:00+03:00", *value)
	}
	return &parsed, nil
}
