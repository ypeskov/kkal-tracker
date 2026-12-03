package skill

import (
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// The golden files of the MCP rendering are generated, never edited by hand: go test ./internal/skill -update-golden.
// The flag does NOT rewrite the zip golden file. That file is the definition of "the zip did not change": it is
// the approved text of the zip skill (see zipGoldenSHA256 for its history), and zipGoldenSHA256 pins it. An intended change
// of the zip text therefore takes two deliberate steps (see zipGoldenSHA256), and review the diff
// of both files: one edit of the template shows its effect on both renderings.
var updateGolden = flag.Bool("update-golden", false, "rewrite the golden files of the skill renderings")

const (
	zipGoldenFile    = "zip_production.golden.md"
	mcpGoldenFile    = "mcp_production.golden.md"
	mcpDevGoldenFile = "mcp_development.golden.md"
)

func readGolden(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("failed to read the golden file: %v (generate it with -update-golden)", err)
	}
	return string(content)
}

// zipGoldenSHA256 is the sha256 of testdata/zip_production.golden.md (sha256sum of the file): the approved text of
// the zip skill. It may change only together with the golden file, and only with the user's line-by-line approval
// of the changed text of the zip skill. No flag updates either of them: edit the golden file to the approved text
// and put its new hash here.
//
// History of the approved text:
//   - 5eec71d9...: SKILL.md of commit 84ffef1 (v5.19.0), the last release before the template
//   - cd553426...: the same text with three sentences changed (MCP response fidelity): Weight → Record says that the
//     answer of add-weight is the stored weigh-in (it used to carry the current time), Profile and health metrics
//     says that a tdee without an activity level in the profile assumes sedentary, and the version question is
//     answered with the version the client prints (a date with a commit suffix), not a date
const zipGoldenSHA256 = "cd553426b251c02b1ed949c435012e824c29542fa683643f3e7cbba771feacfe"

// The golden file itself is pinned: regenerating or editing it does not make a drifted zip rendering pass
func TestZipGoldenFileIsTheApprovedText(t *testing.T) {
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(readGolden(t, zipGoldenFile)))); got != zipGoldenSHA256 {
		t.Errorf("testdata/%s has the sha256 %s, want %s: the file is not the approved text of the zip skill "+
			"(see the comment of zipGoldenSHA256)", zipGoldenFile, got, zipGoldenSHA256)
	}
}

func checkGolden(t *testing.T, name, got string) {
	t.Helper()
	// The zip golden file is never regenerated: a zip rendering that differs from it must fail, with the flag too
	if *updateGolden && name != zipGoldenFile {
		if err := os.WriteFile(filepath.Join("testdata", name), []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if want := readGolden(t, name); got != want {
		advice := "If the change is intended, regenerate with: go test ./internal/skill -update-golden, and review the diff"
		if name == zipGoldenFile {
			advice = "The text of the zip skill must not change by accident: put the changed text into a variant block of " +
				"the MCP rendering, or see the comment of zipGoldenSHA256"
		}
		t.Errorf("the rendering differs from testdata/%s (first difference at byte %d).\n%s", name, firstDifference(got, want), advice)
	}
}

func firstDifference(a, b string) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return i
		}
	}
	return min(len(a), len(b))
}

func mustRenderMCP(t *testing.T, development bool) *MCPSkill {
	t.Helper()
	rendered, err := RenderMCP(Embedded(), Operations, development)
	if err != nil {
		t.Fatalf("RenderMCP(development=%v): %v", development, err)
	}
	return rendered
}

// The production zip rendering is the approved text byte for byte
func TestZipRenderingMatchesTheGoldenFile(t *testing.T) {
	rendered := mustRender(t, false, ProductionURL)
	checkGolden(t, zipGoldenFile, fileContent(t, rendered, SkillFile))
}

func TestMCPRenderingMatchesTheGoldenFiles(t *testing.T) {
	checkGolden(t, mcpGoldenFile, string(mustRenderMCP(t, false).Content))
	checkGolden(t, mcpDevGoldenFile, string(mustRenderMCP(t, true).Content))
}

// renderings returns every rendering of SKILL.md by a label
func renderings(t *testing.T) map[string]string {
	t.Helper()
	return map[string]string{
		"zip production":  fileContent(t, mustRender(t, false, ProductionURL), SkillFile),
		"zip development": fileContent(t, mustRender(t, true, developmentURL), SkillFile),
		"mcp production":  string(mustRenderMCP(t, false).Content),
		"mcp development": string(mustRenderMCP(t, true).Content),
	}
}

func TestRenderingsLeaveNoTemplateSyntax(t *testing.T) {
	for label, text := range renderings(t) {
		for _, leftover := range []string{leftDelimiter, rightDelimiter, "<no value>", "{{", "}}", ".MCP", "<<op", "{tool:"} {
			if strings.Contains(text, leftover) {
				t.Errorf("%s: %q is left in the rendering", label, leftover)
			}
		}
	}
}

func TestMCPRenderingHasNothingOfTheZip(t *testing.T) {
	forbidden := []*regexp.Regexp{
		regexp.MustCompile(`kkal_client`), regexp.MustCompile(`python `), regexp.MustCompile(`API_KEY`),
		// A command line option: "--weight", "--no-target-date"
		regexp.MustCompile(`--[a-z]`),
		regexp.MustCompile(`Base URL`), regexp.MustCompile(`(?i)download the skill`), regexp.MustCompile(`(?i)\bzip\b`),
		regexp.MustCompile(`scripts/`), regexp.MustCompile(`(?i)\bscript\b`), regexp.MustCompile(`https?://`),
		regexp.MustCompile(`kcal\.peskov\.info`), regexp.MustCompile(`-dev\b`), regexp.MustCompile(`X-API-Key`),
		regexp.MustCompile(APIKeyPlaceholder),
	}
	for _, development := range []bool{false, true} {
		text := string(mustRenderMCP(t, development).Content)
		for _, pattern := range forbidden {
			if match := pattern.FindString(text); match != "" {
				t.Errorf("development=%v: the MCP rendering contains %q", development, match)
			}
		}
		// A rejected key: the user checks the key of the connection; a connector is re-added
		for _, part := range []string{"HTTP 401", "Settings → AI", "API Keys", "removed and added again"} {
			if !strings.Contains(text, part) {
				t.Errorf("development=%v: the MCP rendering does not contain %q", development, part)
			}
		}
	}
}

// commandReference matches a script command written as code: `add-weight`
func commandReference(name string) *regexp.Regexp {
	return regexp.MustCompile("`" + regexp.QuoteMeta(name) + "`")
}

func TestRenderingsNameTheirOwnOperations(t *testing.T) {
	texts := renderings(t)
	commands := make(map[string]bool)
	for _, operation := range Operations {
		commands[operation.Command] = true
	}

	for _, operation := range Operations {
		for _, label := range []string{"zip production", "zip development"} {
			if !commandReference(operation.Command).MatchString(texts[label]) &&
				!strings.Contains(texts[label], "kkal_client.py "+operation.Command) {
				t.Errorf("%s: the script command %q is not mentioned", label, operation.Command)
			}
			// A tool name that is also a script command (none today) would be no leak
			if operation.Tool != "" && !commands[operation.Tool] && strings.Contains(texts[label], operation.Tool) {
				t.Errorf("%s: contains the MCP tool name %q", label, operation.Tool)
			}
		}
		if operation.Tool == "" {
			continue
		}
		for _, label := range []string{"mcp production", "mcp development"} {
			if !commandReference(operation.Tool).MatchString(texts[label]) {
				t.Errorf("%s: the tool %q is not mentioned", label, operation.Tool)
			}
			// The script name of the operation must not survive as a command reference, unless it is a tool name too
			if _, isTool := ToolName(toolsAsCommands(), operation.Command); !isTool &&
				commandReference(operation.Command).MatchString(texts[label]) {
				t.Errorf("%s: contains the script command `%s`", label, operation.Command)
			}
		}
	}
}

// toolsAsCommands lists the tool names as commands, to ask "is this word a tool name"
func toolsAsCommands() []Operation {
	var result []Operation
	for _, operation := range Operations {
		if operation.Tool != "" {
			result = append(result, Operation{Command: operation.Tool, Tool: operation.Tool})
		}
	}
	return result
}

func TestOperationTable(t *testing.T) {
	commands, tools := make(map[string]bool), make(map[string]bool)
	validTool := regexp.MustCompile(`^[a-z]+(_[a-z]+)+$`)
	for _, operation := range Operations {
		if operation.Command == "" || commands[operation.Command] {
			t.Errorf("command %q is empty or listed twice", operation.Command)
		}
		commands[operation.Command] = true
		if operation.Tool == "" {
			continue
		}
		if tools[operation.Tool] || !validTool.MatchString(operation.Tool) || operation.Title == "" {
			t.Errorf("tool %q of %q is listed twice, is not snake_case or has no title", operation.Tool, operation.Command)
		}
		tools[operation.Tool] = true
	}
	if len(tools) != 19 {
		t.Errorf("the table has %d tools, want the 19 of the specification", len(tools))
	}
	// The script has every command of the table
	for command := range commands {
		if !strings.Contains(Embedded().Client, `commands.add_parser("`+command+`"`) &&
			!strings.Contains(Embedded().Client, "\""+command+"\",") {
			t.Errorf("the client has no command %q", command)
		}
	}
}

// One source for the names: a renamed tool is renamed in the MCP rendering without touching the template
func TestRenamingAToolRenamesItInTheMCPRendering(t *testing.T) {
	renamed := make([]Operation, len(Operations))
	copy(renamed, Operations)
	for i := range renamed {
		if renamed[i].Command == "add-weight" {
			renamed[i].Tool = "record_weigh_in"
		}
	}

	rendered, err := RenderMCP(Embedded(), renamed, false)
	if err != nil {
		t.Fatal(err)
	}
	text := string(rendered.Content)
	if !strings.Contains(text, "`record_weigh_in`") || strings.Contains(text, "add_weight") {
		t.Error("the MCP rendering does not follow the renamed tool")
	}
	// The zip does not depend on the tool names
	if fileContent(t, mustRender(t, false, ProductionURL), SkillFile) != readGolden(t, zipGoldenFile) {
		t.Error("the zip rendering changed")
	}
}

func TestOperationReferenceFailures(t *testing.T) {
	src := Embedded()
	tests := []struct {
		name  string
		skill string
	}{
		{"unknown operation", src.Skill + "Run `<<op \"no-such-command\">>`.\n"},
		{"unbalanced block", src.Skill + "<<if .MCP>>never closed\n"},
		{"unknown field", src.Skill + "<<.Missing>>\n"},
		{"unknown function", src.Skill + "<<nope>>\n"},
		{"stray delimiter", src.Skill + "a >> b\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := Source{Skill: tt.skill, Client: src.Client}
			if rendered, err := Render(source, false, ProductionURL); !errors.Is(err, ErrSourceLayout) || rendered != nil {
				t.Errorf("Render = %v, %v; want ErrSourceLayout", rendered, err)
			}
			if rendered, err := RenderMCP(source, Operations, false); !errors.Is(err, ErrSourceLayout) || rendered != nil {
				t.Errorf("RenderMCP = %v, %v; want ErrSourceLayout", rendered, err)
			}
		})
	}

	// An operation without a tool can be named in the zip only
	versionOnly := Source{Skill: src.Skill + "<<op \"version\">>\n", Client: src.Client}
	if _, err := Render(versionOnly, false, ProductionURL); err != nil {
		t.Errorf("Render with the version command: %v", err)
	}
	if _, err := RenderMCP(versionOnly, Operations, false); !errors.Is(err, ErrSourceLayout) {
		t.Errorf("RenderMCP with a command that has no tool: error = %v, want ErrSourceLayout", err)
	}
	// A tool that is missing from the table fails the MCP rendering of the unchanged template
	if _, err := RenderMCP(src, Operations[1:], false); !errors.Is(err, ErrSourceLayout) {
		t.Errorf("RenderMCP without the first operation: error = %v, want ErrSourceLayout", err)
	}
}

func TestMCPRenderingStatesTheSkillVersion(t *testing.T) {
	version, err := Version(Embedded().Client)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`).MatchString(version) {
		t.Fatalf("version = %q, want a date", version)
	}
	for _, development := range []bool{false, true} {
		rendered := mustRenderMCP(t, development)
		if rendered.Version != version || !strings.Contains(string(rendered.Content), "The version of this skill is "+version+".") {
			t.Errorf("development=%v: the MCP rendering does not state the version %s of the client", development, version)
		}
	}

	for name, client := range map[string]string{
		"no version":   strings.Replace(Embedded().Client, "SKILL_VERSION = ", "VERSION = ", 1),
		"two versions": Embedded().Client + "SKILL_VERSION = \"2026-01-01\"\n",
		"not a date":   strings.Replace(Embedded().Client, `SKILL_VERSION = "`+version+`"`, `SKILL_VERSION = "v2"`, 1),
	} {
		if _, err := RenderMCP(Source{Skill: Embedded().Skill, Client: client}, Operations, false); !errors.Is(err, ErrSourceLayout) {
			t.Errorf("%s: error = %v, want ErrSourceLayout", name, err)
		}
	}
}

func TestMCPRenderingFrontmatterAndSize(t *testing.T) {
	const maxSkillBytes = 100_000
	production, development := mustRenderMCP(t, false), mustRenderMCP(t, true)

	for label, rendered := range map[string]*MCPSkill{"production": production, "development": development} {
		text := string(rendered.Content)
		// The same name and URI on every server: no "-dev" naming over MCP
		if name, err := FrontmatterName(text); err != nil || name != ProductionName || rendered.Name != ProductionName {
			t.Errorf("%s: frontmatter name = %q, %v; want %q", label, name, err, ProductionName)
		}
		if err := ValidateName(rendered.Name); err != nil {
			t.Errorf("%s: %v", label, err)
		}
		if !strings.HasSuffix(MCPSkillURI, "/"+rendered.Name+"/"+SkillFile) {
			t.Errorf("%s: the URI %s does not end with the skill name and the file", label, MCPSkillURI)
		}
		if n := utf8.RuneCountInString(rendered.Description); n == 0 || n > 1024 || len(rendered.Description) > 1024 {
			t.Errorf("%s: description has %d characters and %d bytes, at most 1024 of each allowed", label, n, len(rendered.Description))
		}
		// The description line is a YAML double-quoted scalar of exactly the listed description
		quoted, err := quoteYAML(rendered.Description)
		if err != nil || !strings.Contains(text, "\ndescription: "+quoted+"\n---\n") {
			t.Errorf("%s: the frontmatter does not hold the quoted description (%v)", label, err)
		}
		if len(rendered.Content) >= maxSkillBytes {
			t.Errorf("%s: SKILL.md has %d bytes, must stay under %d", label, len(rendered.Content), maxSkillBytes)
		}
		t.Logf("%s: SKILL.md has %d bytes, description %d characters", label, len(rendered.Content), utf8.RuneCountInString(rendered.Description))
	}

	devText, prodText := string(development.Content), string(production.Content)
	for _, part := range []string{"# Kkal Tracker: food diary logging (DEV)\n\n> **DEV skill.**", `Start every reply with "[DEV]"`} {
		if !strings.Contains(devText, part) {
			t.Errorf("the development rendering does not contain %q", part)
		}
	}
	if !strings.HasPrefix(development.Description, "DEV/TEST instance") || !strings.Contains(development.Description, "dev or test") {
		t.Errorf("development description = %q", development.Description)
	}
	for _, part := range []string{"DEV", "development server"} {
		if strings.Contains(prodText, part) || strings.Contains(production.Description, part) {
			t.Errorf("the production rendering contains %q", part)
		}
	}
	// Apart from the banner, the title and the description both servers serve the same text
	withoutMarkers := strings.Replace(devText, " (DEV)\n\n"+devBanner, "\n", 1)
	if lines, prodLines := strings.SplitN(withoutMarkers, "\n", 4), strings.SplitN(prodText, "\n", 4); len(lines) != 4 ||
		len(prodLines) != 4 || lines[3] != prodLines[3] {
		t.Error("the development rendering differs from the production one by more than the DEV markers")
	}
}

// The rules that do not depend on the delivery are written once: every line of the zip rendering outside the
// script-specific parts appears in the MCP rendering, apart from the operation names
func TestSharedRulesAreInBothRenderings(t *testing.T) {
	zip := fileContent(t, mustRender(t, false, ProductionURL), SkillFile)
	mcp := string(mustRenderMCP(t, false).Content)

	for _, part := range []string{
		"### 2. Split the phrase into foods and weights", "### 3. Match each food to an ingredient", "### 4. New foods",
		"**One-off foods.**", "- Limits: weight up to 10000 g, `kcal_per_100g` 0–900, macros and fibre 0–100 g per 100 g",
		"### 7. Reply to the user", "Columns, always in this order: Ккал, Ж, У, Б, Клетчатка",
		"|         | Ккал  | Ж, г | У, г | Б, г | Клетчатка, г |", "## Fixing mistakes", "### Correcting the ingredient list",
		"## Weight", "## Weight goal", "## Profile and health metrics", "## Reports", "## Error handling",
		"**The skill cannot change the profile.**", "One weigh-in per day is the norm",
	} {
		if !strings.Contains(zip, part) || !strings.Contains(mcp, part) {
			t.Errorf("%q is not in both renderings", part)
		}
	}

	// Lines without any call syntax are identical; count how much of the zip text is shared
	mcpLines := make(map[string]bool)
	for line := range strings.SplitSeq(mcp, "\n") {
		mcpLines[line] = true
	}
	shared, total := 0, 0
	for line := range strings.SplitSeq(zip, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		total++
		if mcpLines[line] {
			shared++
		}
	}
	t.Logf("%d of %d non-empty lines of the zip rendering are identical in the MCP rendering", shared, total)
	if shared*2 < total {
		t.Errorf("only %d of %d lines are shared: the renderings drifted apart", shared, total)
	}
}
