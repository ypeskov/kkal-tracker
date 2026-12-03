package skill

import (
	"regexp"
	"strings"
	"testing"
)

// withTemplateCommit sets the build-time commit for one test
func withTemplateCommit(t *testing.T, commit string) {
	t.Helper()
	previous := TemplateCommit
	TemplateCommit = commit
	t.Cleanup(func() { TemplateCommit = previous })
}

var invalidCommits = []string{"8ef32b", "8EF32B6", "8ef32bg", "v5.20.0", "8ef32b6\n", ` 8ef32b6`, `8ef32b6"`, "$(id)", strings.Repeat("a", 41)}

// The tests and a plain go build have no commit: the version is the date of the client, as before
func TestVersionWithoutABuildCommit(t *testing.T) {
	if TemplateCommit != "" {
		t.Fatalf("TemplateCommit = %q in the tests, want it empty: the golden files are rendered without a suffix", TemplateCommit)
	}
	date, err := Version(Embedded().Client)
	if err != nil {
		t.Fatal(err)
	}
	if commit, ok := BuildCommit(); commit != "" || !ok {
		t.Errorf("BuildCommit() = %q, %v; want none and valid", commit, ok)
	}
	if got := EffectiveVersion(date); got != date {
		t.Errorf("EffectiveVersion = %q, want the date %q", got, date)
	}
}

func TestBuildCommitValidation(t *testing.T) {
	for _, commit := range []string{"8ef32b6", "8ef32b6a1", strings.Repeat("0123456789abcdef", 2) + "01234567"} {
		withTemplateCommit(t, commit)
		if got, ok := BuildCommit(); got != commit || !ok {
			t.Errorf("BuildCommit() with %q = %q, %v; want it accepted", commit, got, ok)
		}
		if got := EffectiveVersion("2026-12-03"); got != "2026-12-03+"+commit {
			t.Errorf("EffectiveVersion with %q = %q", commit, got)
		}
	}
	for _, commit := range invalidCommits {
		withTemplateCommit(t, commit)
		if got, ok := BuildCommit(); got != "" || ok {
			t.Errorf("BuildCommit() with %q = %q, %v; want it refused", commit, got, ok)
		}
		if got := EffectiveVersion("2026-12-03"); got != "2026-12-03" {
			t.Errorf("EffectiveVersion with the invalid commit %q = %q, want the date alone", commit, got)
		}
	}
}

// With a build commit both deliveries show <date>+<commit>: the client of the zip in its SKILL_VERSION line, the
// MCP skill in its text and as the version of the rendering. Nothing else changes.
func TestRenderingsWithABuildCommit(t *testing.T) {
	date, err := Version(Embedded().Client)
	if err != nil {
		t.Fatal(err)
	}
	plainZip := mustRender(t, false, ProductionURL)
	plainMCP := mustRenderMCP(t, false)

	withTemplateCommit(t, "8ef32b6")
	want := date + "+8ef32b6"

	for _, development := range []bool{false, true} {
		baseURL := ProductionURL
		if development {
			baseURL = "http://localhost:8080"
		}
		zip := mustRender(t, development, baseURL)
		client := fileContent(t, zip, ClientFile)
		lines := regexp.MustCompile(`(?m)^SKILL_VERSION = "(.*)"$`).FindAllStringSubmatch(client, -1)
		if len(lines) != 1 || lines[0][1] != want {
			t.Errorf("development=%v: SKILL_VERSION lines of the zip client = %v, want one with %q", development, lines, want)
		}
		// The key placeholder is still there for WithAPIKey
		if _, err := zip.WithAPIKey(strings.Repeat("a", 64)); err != nil {
			t.Errorf("development=%v: WithAPIKey after the version was written: %v", development, err)
		}

		mcp := mustRenderMCP(t, development)
		if mcp.Version != want || !strings.Contains(string(mcp.Content), "The version of this skill is "+want+".") {
			t.Errorf("development=%v: MCP version = %q, want %q in the rendering and in its text", development, mcp.Version, want)
		}
	}

	// Only the version differs from the renderings without a commit
	zip := mustRender(t, false, ProductionURL)
	if fileContent(t, zip, SkillFile) != fileContent(t, plainZip, SkillFile) {
		t.Error("SKILL.md of the zip changed with the build commit: the version is in the client only")
	}
	if got := strings.Replace(fileContent(t, zip, ClientFile), `"`+want+`"`, `"`+date+`"`, 1); got != fileContent(t, plainZip, ClientFile) {
		t.Error("the zip client differs from the source in more than its SKILL_VERSION line")
	}
	if got := strings.ReplaceAll(string(mustRenderMCP(t, false).Content), want, date); got != string(plainMCP.Content) {
		t.Error("the MCP rendering differs in more than the version")
	}
}

// A value that is not a commit id never reaches a skill: both renderings are the ones without a commit
func TestRenderingsWithAnInvalidBuildCommit(t *testing.T) {
	plainZip := mustRender(t, false, ProductionURL)
	plainMCP := mustRenderMCP(t, false)

	for _, commit := range invalidCommits {
		withTemplateCommit(t, commit)
		zip := mustRender(t, false, ProductionURL)
		if fileContent(t, zip, ClientFile) != fileContent(t, plainZip, ClientFile) || fileContent(t, zip, SkillFile) != fileContent(t, plainZip, SkillFile) {
			t.Errorf("the zip rendering with the invalid commit %q differs from the one without a commit", commit)
		}
		mcp := mustRenderMCP(t, false)
		if mcp.Version != plainMCP.Version || string(mcp.Content) != string(plainMCP.Content) {
			t.Errorf("the MCP rendering with the invalid commit %q differs from the one without a commit", commit)
		}
	}
}
