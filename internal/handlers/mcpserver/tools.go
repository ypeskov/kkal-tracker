package mcpserver

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"ypeskov/kkal-tracker/internal/skill"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// call is one tool call of an authenticated user
type call struct {
	h      *Handler
	userID int
	tool   string
}

// json answers with value as JSON text
func (c *call) json(value any) *mcp.CallToolResult {
	text, err := encodeJSON(value)
	if err != nil {
		return c.fail(genericFailure, err)
	}
	return textResult(text)
}

// reject answers a rule violation; err must be a message that is safe to show (it names the argument and the rule)
func (c *call) reject(err error) *mcp.CallToolResult {
	return errorResult(err.Error())
}

// fail answers an internal failure: the error goes to the log, the client gets only the generic message
func (c *call) fail(message string, err error, attrs ...any) *mcp.CallToolResult {
	c.h.logger.Error("MCP tool failed", append([]any{"tool", c.tool, "error", err, "user_id", c.userID}, attrs...)...)
	return errorResult(message)
}

// tooLarge refuses a list that does not fit into one result. A part of a period would be summed up as if it were
// the whole, so nothing is returned.
func (c *call) tooLarge(count int, items, advice string) *mcp.CallToolResult {
	return errorResult(fmt.Sprintf("The result is too large: %d %s found. Nothing is returned, because a part of the "+
		"list would be taken for the whole. %s", count, items, advice))
}

// toolSpec is the implementation of one operation of skill.Operations: its description and its registration.
// Descriptions may use {tool:<command>} for the name of another tool and the limit placeholders of limits.go.
type toolSpec struct {
	description string
	register    func(h *Handler, tool *mcp.Tool) error
	// list marks a tool whose result grows with the user's data up to the result cap
	list bool
}

// metaMaxResultSizeChars is the size up to which Claude Code keeps a text result of the tool in the conversation.
// Without it a result above 50,000 characters is moved to a file that the model has to read separately; the list
// tools declare the cap of this server instead, so one rule decides for every client.
const metaMaxResultSizeChars = "anthropic/maxResultSizeChars"

// asList marks the spec of a list tool
func asList(spec toolSpec) toolSpec {
	spec.list = true
	return spec
}

// define builds the spec of a tool with the arguments In. The input schema is inferred from In: a field without
// omitempty is required, the jsonschema tag is the description of the argument.
func define[In any](description string, run func(c *call, in In) *mcp.CallToolResult) toolSpec {
	return toolSpec{description: description, register: func(h *Handler, tool *mcp.Tool) error {
		schema, err := jsonschema.For[In](nil)
		if err != nil {
			return fmt.Errorf("tool %s: %w", tool.Name, err)
		}
		if err := h.expandSchema(tool.Name, schema); err != nil {
			return err
		}
		tool.InputSchema = schema

		// Out is any: no output schema and no structured copy of the result
		mcp.AddTool(h.server, tool, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
			userID, ok := userIDFrom(ctx)
			if !ok {
				// Fail closed: without the user of the key no tool touches any data
				h.logger.Error("MCP tool called without an authenticated user", "tool", tool.Name)
				return errorResult(genericFailure), nil, nil
			}
			c := &call{h: h, userID: userID, tool: tool.Name}
			return h.capped(c, run(c, in)), nil, nil
		})
		return nil
	}}
}

// toolSpecs maps the script command of an operation, its stable ID in skill.Operations, to its tool
var toolSpecs = map[string]toolSpec{
	"ingredients":       asList(listIngredientsTool),
	"add":               addMealTool,
	"entries":           asList(listEntriesTool),
	"totals":            getTotalsTool,
	"edit":              editEntryTool,
	"delete":            deleteEntryTool,
	"add-ingredient":    addIngredientTool,
	"edit-ingredient":   editIngredientTool,
	"delete-ingredient": deleteIngredientTool,
	"weights":           asList(listWeightsTool),
	"add-weight":        addWeightTool,
	"edit-weight":       editWeightTool,
	"delete-weight":     deleteWeightTool,
	"goal":              getGoalTool,
	"set-goal":          setGoalTool,
	"clear-goal":        clearGoalTool,
	"profile":           getProfileTool,
	"metrics":           getMetricsTool,
	"report":            asList(getReportTool),
}

// registerTools adds one tool per operation that has a tool name. The names, the titles and the kinds come from
// the operation table; an operation without an implementation, or the reverse, is an error.
func (h *Handler) registerTools() error {
	registered := 0
	for _, operation := range h.operations {
		if operation.Tool == "" {
			continue
		}
		spec, ok := toolSpecs[operation.Command]
		if !ok {
			return fmt.Errorf("operation %q has no tool implementation", operation.Command)
		}
		description, err := h.expand(operation.Tool, spec.description)
		if err != nil {
			return err
		}
		tool := &mcp.Tool{
			Name:        operation.Tool,
			Title:       h.marked(operation.Title),
			Description: h.marked(description),
			Annotations: annotations(operation, h.marked(operation.Title)),
		}
		if spec.list {
			tool.Meta = mcp.Meta{metaMaxResultSizeChars: h.maxResultBytes}
		}
		if err := spec.register(h, tool); err != nil {
			return err
		}
		registered++
	}
	if registered != len(toolSpecs) {
		return fmt.Errorf("%d tools are implemented but the operation table names %d", len(toolSpecs), registered)
	}
	return nil
}

func annotations(operation skill.Operation, title string) *mcp.ToolAnnotations {
	// The tools work on the tracker only: a closed world
	closedWorld := false
	result := &mcp.ToolAnnotations{Title: title, ReadOnlyHint: operation.ReadOnly(), OpenWorldHint: &closedWorld}
	if !operation.ReadOnly() {
		// A client decides by these hints which calls need the user's confirmation. Only a tool that purely adds
		// is not destructive: one that overwrites stored values loses the old ones as surely as a delete.
		// The hint is always sent: its default is "destructive".
		destructive := operation.Destructive()
		result.DestructiveHint = &destructive
		result.IdempotentHint = operation.Idempotent
	}
	return result
}

// toolName returns the registered name of the tool of a script command
func (h *Handler) toolName(command string) (string, error) {
	name, ok := skill.ToolName(h.operations, command)
	if !ok {
		return "", fmt.Errorf("no tool for the operation %q", command)
	}
	return name, nil
}

var (
	toolReference   = regexp.MustCompile(`\{tool:([a-z-]+)\}`)
	leftPlaceholder = regexp.MustCompile(`\{[A-Za-z:-]+\}`)
)

// expand fills the placeholders of a description: the tool names of the operation table and the limits
func (h *Handler) expand(where, text string) (string, error) {
	var failure error
	text = toolReference.ReplaceAllStringFunc(text, func(reference string) string {
		name, err := h.toolName(toolReference.FindStringSubmatch(reference)[1])
		if err != nil {
			failure = err
		}
		return name
	})
	if failure != nil {
		return "", fmt.Errorf("%s: %w", where, failure)
	}
	text = h.limits.expand(text)
	if left := leftPlaceholder.FindString(text); left != "" {
		return "", fmt.Errorf("%s: unknown placeholder %s", where, left)
	}
	return strings.TrimSpace(text), nil
}

// expandSchema fills the placeholders of every argument description; an argument without a description is an error
func (h *Handler) expandSchema(where string, schema *jsonschema.Schema) error {
	for name, property := range schema.Properties {
		path := where + "." + name
		if strings.TrimSpace(property.Description) == "" {
			return fmt.Errorf("%s: the argument has no description", path)
		}
		description, err := h.expand(path, property.Description)
		if err != nil {
			return err
		}
		property.Description = description

		for _, nested := range []*jsonschema.Schema{property, property.Items} {
			if nested != nil && len(nested.Properties) > 0 {
				if err := h.expandSchema(path, nested); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// capped is the last guard of the result cap. The list tools handle the cap themselves; for every other tool the
// cap is out of reach, and a result that still exceeds it is refused instead of being cut.
func (h *Handler) capped(c *call, result *mcp.CallToolResult) *mcp.CallToolResult {
	if size := resultSize(result); size > h.maxResultBytes {
		h.logger.Error("MCP tool result exceeds the cap", "tool", c.tool, "user_id", c.userID, "bytes", size, "limit", h.maxResultBytes)
		return errorResult("The result is too large to return")
	}
	return result
}
