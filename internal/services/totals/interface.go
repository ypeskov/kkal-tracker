package totals

// Servicer defines the totals contract used by the MCP tools.
type Servicer interface {
	GetTotals(userID int, req *Request) (*Result, error)
}
