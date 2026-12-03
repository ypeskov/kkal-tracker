package skill

// Kind tells what an operation does to the user's data
type Kind int

const (
	// KindRead only reads
	KindRead Kind = iota
	// KindWrite only adds data: nothing that is stored is changed or lost
	KindWrite
	// KindUpdate overwrites stored values; the previous values are gone and cannot be restored
	KindUpdate
	// KindDestructive deletes data and cannot be undone
	KindDestructive
)

// Operation is one thing the skill can do, under the two names it has: the command of the script in the zip
// (scripts/kkal_client.py) and the tool of the MCP server.
type Operation struct {
	// Command is the script command and the stable ID of the operation: the template refers to operations by it
	Command string
	// Tool is the MCP tool name; empty when the operation has no tool
	Tool string
	// Title is the human-readable title of the MCP tool
	Title string
	Kind  Kind
	// Idempotent: the same call a second time changes nothing more (it may answer an error, e.g. "not found")
	Idempotent bool
}

// ReadOnly reports whether the operation changes nothing
func (o Operation) ReadOnly() bool { return o.Kind == KindRead }

// Destructive reports whether the operation can lose stored data: by overwriting it or by deleting it
func (o Operation) Destructive() bool { return o.Kind == KindUpdate || o.Kind == KindDestructive }

// Operations is the single table of the operation names. The MCP server registers its tools from it and both
// renderings of SKILL.md take the names from it, so a tool cannot be renamed without the skill text following.
var Operations = []Operation{
	{Command: "ingredients", Tool: "list_ingredients", Title: "List ingredients", Kind: KindRead},
	{Command: "add", Tool: "add_meal", Title: "Log a meal", Kind: KindWrite},
	{Command: "entries", Tool: "list_entries", Title: "List diary entries", Kind: KindRead},
	{Command: "totals", Tool: "get_totals", Title: "Meal and day totals", Kind: KindRead},
	{Command: "edit", Tool: "edit_entry", Title: "Edit a diary entry", Kind: KindUpdate, Idempotent: true},
	{Command: "delete", Tool: "delete_entry", Title: "Delete a diary entry", Kind: KindDestructive, Idempotent: true},
	// A second add of the same name is refused as a name conflict and stores nothing
	{Command: "add-ingredient", Tool: "add_ingredient", Title: "Add an ingredient", Kind: KindWrite, Idempotent: true},
	{Command: "edit-ingredient", Tool: "edit_ingredient", Title: "Edit an ingredient", Kind: KindUpdate, Idempotent: true},
	{Command: "delete-ingredient", Tool: "delete_ingredient", Title: "Delete an ingredient", Kind: KindDestructive, Idempotent: true},
	{Command: "weights", Tool: "list_weights", Title: "List weigh-ins", Kind: KindRead},
	{Command: "add-weight", Tool: "add_weight", Title: "Record a weigh-in", Kind: KindWrite},
	{Command: "edit-weight", Tool: "edit_weight", Title: "Edit a weigh-in", Kind: KindUpdate, Idempotent: true},
	{Command: "delete-weight", Tool: "delete_weight", Title: "Delete a weigh-in", Kind: KindDestructive, Idempotent: true},
	{Command: "goal", Tool: "get_goal", Title: "Weight goal progress", Kind: KindRead},
	{Command: "set-goal", Tool: "set_goal", Title: "Set the weight goal", Kind: KindUpdate, Idempotent: true},
	{Command: "clear-goal", Tool: "clear_goal", Title: "Remove the weight goal", Kind: KindDestructive, Idempotent: true},
	{Command: "profile", Tool: "get_profile", Title: "Show the profile", Kind: KindRead},
	{Command: "metrics", Tool: "get_metrics", Title: "Health metrics", Kind: KindRead},
	{Command: "report", Tool: "get_report", Title: "Weight and calorie report", Kind: KindRead},
	// The MCP rendering states its version in the text, so the script command has no tool
	{Command: "version"},
}

// ToolName returns the MCP tool of a script command from ops; ok is false for an unknown command or one without a tool
func ToolName(ops []Operation, command string) (name string, ok bool) {
	for _, operation := range ops {
		if operation.Command == command {
			return operation.Tool, operation.Tool != ""
		}
	}
	return "", false
}
