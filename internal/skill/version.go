package skill

import (
	"fmt"
	"regexp"
)

// TemplateCommit is the short id of the last commit that changed the skill template
// (git log -1 --format=%h -- skills/kkal-tracker-food-log/). A file cannot hold the id of its own commit, so the
// build sets it:
//
//	go build -ldflags "-X ypeskov/kkal-tracker/internal/skill.TemplateCommit=<id>"
//
// It is empty in tests and in a plain go build: the version of the skill is then the date alone.
var TemplateCommit string

// validCommit is a git commit id, abbreviated or full
var validCommit = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// versionSeparator joins the date and the commit: 2026-12-03+8ef32b6
const versionSeparator = "+"

// BuildCommit returns the commit the build was given and whether it is usable. An empty value is valid (no
// suffix); anything that is not a commit id is not, and is never written into a skill.
func BuildCommit() (commit string, ok bool) {
	if TemplateCommit == "" {
		return "", true
	}
	if !validCommit.MatchString(TemplateCommit) {
		return "", false
	}
	return TemplateCommit, true
}

// EffectiveVersion is the version both deliveries show: SKILL_VERSION of the client (a date) and, when the build
// knows it, the commit of the template, e.g. 2026-12-03+8ef32b6. Two changes of one day differ by the commit.
func EffectiveVersion(date string) string {
	commit, _ := BuildCommit()
	if commit == "" {
		return date
	}
	return date + versionSeparator + commit
}

// withEffectiveVersion rewrites the SKILL_VERSION line of the client to the effective version, so that the
// version command of a downloaded client prints it. Without a build commit the client is returned as it is.
func withEffectiveVersion(client string) (string, error) {
	date, err := Version(client)
	if err != nil {
		return "", err
	}
	effective := EffectiveVersion(date)
	if effective == date {
		return client, nil
	}
	return replaceOnce(ClientFile, client, fmt.Sprintf(`SKILL_VERSION = "%s"`, date), fmt.Sprintf(`SKILL_VERSION = "%s"`, effective))
}
