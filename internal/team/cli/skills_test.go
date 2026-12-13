package cli

import (
	"bytes"
	"errors"
	"regexp"
	"strings"
	"testing"
)

func TestCollaborationSkillWorksWithoutConnectedHost(t *testing.T) {
	t.Setenv("GO_BOT_ID", "")
	for _, reference := range []string{"", "coordinator", "member"} {
		args := []string{"skills", "get", "team-collaboration"}
		if reference != "" {
			args = append(args, "--reference", reference)
		}
		var out, stderr bytes.Buffer
		if code := Run(t.Context(), args, &out, &stderr); code != 0 || stderr.Len() != 0 {
			t.Fatalf("skill tried to use a connection or failed: %d %s", code, stderr.String())
		}
		if reference == "" && !strings.Contains(out.String(), "name: team-collaboration") {
			t.Fatal("missing Skill metadata")
		}
		if !strings.Contains(out.String(), "# ") {
			t.Fatal("missing readable guide")
		}
	}
}

func TestCollaborationSkillReferenceLinksResolve(t *testing.T) {
	var overview, stderr bytes.Buffer
	if code := Run(t.Context(), []string{"skills", "get", "team-collaboration"}, &overview, &stderr); code != 0 {
		t.Fatal(code, stderr.String())
	}
	links := regexp.MustCompile("go-bot team skills get team-collaboration --reference ([a-z]+)").FindAllStringSubmatch(overview.String(), -1)
	if len(links) == 0 {
		t.Fatal("skill has no reference entry points")
	}
	for _, link := range links {
		var out bytes.Buffer
		if code := Run(t.Context(), []string{"skills", "get", "team-collaboration", "--reference", link[1]}, &out, &stderr); code != 0 || out.Len() == 0 {
			t.Fatalf("broken reference %q: %d %s", link[1], code, stderr.String())
		}
	}
}

func TestSkillRejectsUnknownNamesPathsAndRemovedHelpCommand(t *testing.T) {
	for _, args := range [][]string{
		{"help"}, {"skills"}, {"skills", "get", "unknown"},
		{"skills", "get", "team-collaboration", "--reference", "../server.go"},
		{"skills", "get", "team-collaboration", "--reference", "/etc/passwd"},
		{"skills", "get", "team-collaboration", "extra"},
		{"skills", "get", "team-collaboration", "--unknown"},
	} {
		var out, stderr bytes.Buffer
		if code := Run(t.Context(), args, &out, &stderr); code != 2 || out.Len() != 0 || stderr.Len() == 0 {
			t.Fatalf("invalid skill request %v: %d %q %q", args, code, out.String(), stderr.String())
		}
	}
}

type failedSkillWriter struct{}

func (failedSkillWriter) Write([]byte) (int, error) { return 0, errors.New("closed output") }

func TestSkillReportsOutputFailure(t *testing.T) {
	var stderr bytes.Buffer
	if code := Run(t.Context(), []string{"skills", "get", "team-collaboration"}, failedSkillWriter{}, &stderr); code != 1 || stderr.Len() == 0 {
		t.Fatal(code, stderr.String())
	}
}
