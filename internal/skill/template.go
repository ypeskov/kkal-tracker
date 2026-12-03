package skill

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"text/template"
)

// SKILL.md is a text/template with these delimiters: the text is full of JSON braces, and neither pair occurs in it.
// It uses two constructs only: variant blocks (<<if .MCP>>...<<else>>...<<end>>) for the parts that differ between
// the zip and the MCP rendering, and operation references (<<op "add-weight">>) that render the script command in
// the zip and the tool name over MCP.
const (
	leftDelimiter  = "<<"
	rightDelimiter = ">>"
)

// MCPSkillURI is the resource URI of the skill served over MCP; the segment before the file equals the skill name
const MCPSkillURI = "skill://" + ProductionName + "/" + SkillFile

const (
	mcpDevDescription = `DEV/TEST instance of the Kkal Tracker skill. It works on the development tracker, ` +
		`not on the real diary. Use it ONLY when the current message itself names the dev or test ` +
		`tracker — "запиши на дев", "в тестовый трекер", "на тестовый сервер", "log it to dev". The mention is ` +
		`required in every request — an earlier dev request in the same conversation does not carry over. ` +
		`The one exception is editing or deleting an entry, an ingredient or a weigh-in that was created through ` +
		`this development server, which is always done here. ` +
		`For every other "I ate X" / "запиши еду" request use the production Kkal Tracker instead.`

	maxDescriptionLength = 1024
)

// skillVersion finds the version of the skill in the client source: SKILL_VERSION, a plain date, is the single
// version of both renderings. A build that knows the commit of the template adds it (EffectiveVersion).
var skillVersion = regexp.MustCompile(`(?m)^SKILL_VERSION = "(\d{4}-\d{2}-\d{2})"$`)

// MCPSkill is SKILL.md rendered for the MCP server: one file, no client and no key
type MCPSkill struct {
	Name        string
	Description string
	// Version is SKILL_VERSION of the embedded client, with the commit of the template when the build knows it
	Version string
	Content []byte
}

// Version returns SKILL_VERSION of the client source: the date of the last change of the skill
func Version(client string) (string, error) {
	matches := skillVersion.FindAllStringSubmatch(client, -1)
	if len(matches) != 1 {
		return "", fmt.Errorf("%w: %s: expected exactly one SKILL_VERSION date, found %d", ErrSourceLayout, ClientFile, len(matches))
	}
	return matches[0][1], nil
}

// RenderMCP builds SKILL.md as the MCP server serves it: the tools of ops instead of the script commands, no base
// URL, no key and no client. A development server marks the skill with the DEV banner and a description that
// restricts it to messages naming the dev or test tracker; the name and the URI stay the same on every server.
func RenderMCP(src Source, ops []Operation, development bool) (*MCPSkill, error) {
	date, err := Version(src.Client)
	if err != nil {
		return nil, err
	}
	version := EffectiveVersion(date)

	text, err := executeTemplate(src.Skill, ops, true, version)
	if err != nil {
		return nil, err
	}

	lines := strings.Split(text, "\n")
	if len(lines) < 4 || lines[0] != "---" || !strings.HasPrefix(lines[1], "name: ") ||
		!strings.HasPrefix(lines[2], "description: ") || lines[3] != "---" {
		return nil, fmt.Errorf("%w: %s: frontmatter must be the name and description lines", ErrSourceLayout, SkillFile)
	}
	description := strings.TrimPrefix(lines[2], "description: ")
	if development {
		description = mcpDevDescription
	}
	if description == "" || len(description) > maxDescriptionLength {
		return nil, fmt.Errorf("%w: %s: description must have 1 to %d bytes, has %d",
			ErrSourceLayout, SkillFile, maxDescriptionLength, len(description))
	}
	// The description holds ": " and quotes, which a YAML parser rejects in a plain scalar: MCP clients verify the
	// frontmatter with one, so it is written as a double-quoted scalar (a JSON string is one)
	quoted, err := quoteYAML(description)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: description: %v", ErrSourceLayout, SkillFile, err)
	}
	lines[2] = "description: " + quoted
	text = strings.Join(lines, "\n")

	if development {
		text, err = replaceOnce(SkillFile, text, title, strings.TrimSuffix(title, "\n")+" (DEV)\n\n"+devBanner)
		if err != nil {
			return nil, err
		}
	}
	if err := checkName(text, ProductionName); err != nil {
		return nil, err
	}

	return &MCPSkill{Name: ProductionName, Description: description, Version: version, Content: []byte(text)}, nil
}

// executeTemplate renders SKILL.md for the zip (mcp false) or for the MCP server. An operation reference to a
// command that is not in ops, or over MCP to one without a tool, fails the rendering, and so does any delimiter
// left in the result.
func executeTemplate(source string, ops []Operation, mcp bool, version string) (string, error) {
	fail := func(err error) (string, error) {
		return "", fmt.Errorf("%w: %s: template: %v", ErrSourceLayout, SkillFile, err)
	}

	commands := make(map[string]Operation, len(ops))
	for _, operation := range ops {
		commands[operation.Command] = operation
	}
	funcs := template.FuncMap{"op": func(command string) (string, error) {
		operation, ok := commands[command]
		switch {
		case !ok:
			return "", fmt.Errorf("unknown operation %q", command)
		case !mcp:
			return operation.Command, nil
		case operation.Tool == "":
			return "", fmt.Errorf("operation %q has no MCP tool", command)
		}
		return operation.Tool, nil
	}}

	tmpl, err := template.New(SkillFile).Delims(leftDelimiter, rightDelimiter).Option("missingkey=error").
		Funcs(funcs).Parse(source)
	if err != nil {
		return fail(err)
	}
	// A map, so that missingkey=error catches a misspelled field
	data := map[string]any{"MCP": mcp}
	if mcp {
		data["Version"] = version
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, data); err != nil {
		return fail(err)
	}

	text := out.String()
	for _, leftover := range []string{leftDelimiter, rightDelimiter, "<no value>"} {
		if strings.Contains(text, leftover) {
			return fail(fmt.Errorf("%q is left in the rendered text", leftover))
		}
	}
	return text, nil
}

// quoteYAML writes s as a YAML double-quoted scalar
func quoteYAML(s string) (string, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(s); err != nil {
		return "", err
	}
	return strings.TrimSuffix(out.String(), "\n"), nil
}
