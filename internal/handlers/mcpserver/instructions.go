package mcpserver

import (
	"strings"

	"ypeskov/kkal-tracker/internal/skill"
)

// instructionsText is what every client reads on connecting, also one that never loads the skill: the rules without
// which a model would log wrong data. The reply format stays in the skill.
const instructionsText = `Kkal Tracker: the calorie and weight tracker of one user, the owner of the API key of this connection. Every tool works on that user's data only.

- Before logging food call {tool:ingredients} and match every food against the list. Use the ingredient_id of the ingredient that matches; never invent an ingredient_id.
- A food that is not in the list is logged with new_ingredient: kcal_per_100g and, when known, fats, carbs, proteins and fiber per 100 g. Set one_off: true for a dish that should not be saved to the list (a restaurant, a party). Leave unknown values out, never send them as 0: 0 is a real zero.
- A meal is one {tool:add} call with all its foods (1-{maxItems} items). It is atomic: one rejected item saves nothing. When it answers with existing_ingredient, use that ingredient_id instead of creating a duplicate and send the meal again.
- After logging call {tool:totals} with the day and the entry ids of the answer, and report the meal and the day from its numbers. Do not add them up yourself.
- Dates are written YYYY-MM-DD. A day the user names ("today", "yesterday") is the user's local calendar day. Ask instead of guessing when the day, an amount or a body weight is unclear.
- Confirm with the user before a tool that deletes: {tool:delete}, {tool:delete-ingredient}, {tool:delete-weight}, {tool:clear-goal}.
- The complete rules (matching, estimating a new food, the reply format, weight, goal, reports) are in the skill ` + skill.MCPSkillURI + `, a resource of this server. Read it when your client has not loaded it as a skill.`

const devInstructions = DevMarker + `This is the DEVELOPMENT Kkal Tracker with test data, not the user's real diary. Use it only when the user names the dev or test tracker.`

func (h *Handler) buildInstructions() (string, error) {
	text, err := h.expand("instructions", instructionsText)
	if err != nil {
		return "", err
	}
	if h.development {
		// The first line: a client without the skill has nothing else to tell the instances apart
		text = strings.Join([]string{devInstructions, text}, "\n\n")
	}
	return text, nil
}
