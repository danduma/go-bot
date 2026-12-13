package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestStandaloneCLIHelpAndSkillsNeedNoHost(t *testing.T) {
	t.Setenv("GO_BOT_ID", "")
	for _, args := range [][]string{{"--help"}, {"team", "--help"}, {"team", "skills", "get", "team-collaboration"}, {"team", "skills", "get", "team-collaboration", "--reference", "coordinator"}} {
		var out, stderr bytes.Buffer
		if code := Run(t.Context(), args, &out, &stderr); code != 0 || stderr.Len() != 0 || out.Len() == 0 {
			t.Fatal(args, code, out.String(), stderr.String())
		}
	}
	var out, stderr bytes.Buffer
	if code := Run(t.Context(), []string{"serve"}, &out, &stderr); code != 2 || !strings.Contains(stderr.String(), "unknown command") {
		t.Fatal(code, stderr.String())
	}
}
