package integration

import (
	"context"
	"os"
	"testing"
	"time"

	"kami/internal/config"
)

// Check production initialization only: no model calls or generated UI.
func TestDockerSpaceDesignReferencesInitialization(t *testing.T) {
	if os.Getenv("RUN_DOCKER_INTEGRATION") != "1" {
		t.Skip("requires built Host image")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	c := dockerFixtureConfig()
	c.Model.Main = config.MainModel{Provider: "custom", Name: "fixture", Protocol: "responses", BaseURL: "http://127.0.0.1:1/v1", Auth: "bearer", APIKey: "fixture", ContextWindow: config.ModelContextWindow}
	manager := newFixtureManager(t, c)
	defer func() {
		cleanup, done := context.WithTimeout(context.Background(), 20*time.Second)
		defer done()
		if err := manager.Delete(cleanup); err != nil {
			t.Error(err)
		}
	}()
	if err := manager.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	check := `
const fs=require('fs'),p=require('path'),assert=require('assert');
const source='/usr/share/kami/design/awesome-design-md';
function files(dir,prefix='') { return fs.readdirSync(dir,{withFileTypes:true}).flatMap(e=>e.isDirectory()?files(p.join(dir,e.name),prefix+e.name+'/'):[prefix+e.name]).sort(); }
const names=files(source);
assert(names.includes('README.md') && names.includes('LICENSE'));
assert(names.some(name=>name.endsWith('/DESIGN.md')));
assert(!names.some(name=>name.startsWith('.git/')));
assert(!fs.existsSync('/root/harness/.dsh/skills/design-taste-frontend'));
assert(fs.readFileSync('/root/harness/.dsh/skills/space-builder/SKILL.md','utf8').includes(source+'/README.md'));
if(fs.existsSync('/root/harness/workspaces')) assert(!files('/root/harness/workspaces').some(name=>name.includes('awesome-design-md/')));
`
	manager.Exec(t, ctx, "node", "-e", check)

	if err := manager.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := manager.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	manager.Exec(t, ctx, "node", "-e", check)

	t.Log("Host exposes image-supplied design documents directly without starting a Space conversation or copying per-chat references; no model endpoint was used")
}
