package host

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"kami/internal/executor"
)

// A job sees its app's published files and writes only in its temporary folder. What it
// leaves running ends with it.
func TestAppJobIsConfinedToItsApp(t *testing.T) {
	builder, err := executor.NewVerifiedBuilder("container")
	if err != nil {
		t.Skip("needs the Host image: " + err.Error())
	}
	root := shortFolder(t, "/root")
	t.Setenv("TMPDIR", root) // Every job is closed off from /tmp, which would hide mistakes.
	f := newAppJobsFixture(t, root, builder)
	private := filepath.Join(root, ".dsh", "credentials.json")
	home := filepath.Join(root, "home", "notes.txt")
	for _, path := range []string{private, home} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte("synthetic"), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	other := f.publishJob("")
	app := f.publishJob(`
import { readFile, writeFile } from 'node:fs/promises'
import { spawn } from 'node:child_process'
import { tmpdir } from 'node:os'
const works = async what => { try { await what; return true } catch { return false } }
spawn('sleep', ['98765'], { detached: true, stdio: 'ignore' }).unref()
await kami.records.collection('seen').put({
  own: await works(readFile('kami.json')), temporary: await works(writeFile(tmpdir() + '/a', 'x')),
  secrets: await works(readFile('` + private + `')), home: await works(readFile('` + home + `')),
  other: await works(readFile('` + filepath.Join(other.ProjectPath, "kami.json") + `')), database: await works(readFile(import.meta.dirname + '/../../../records.sqlite')),
  project: await works(writeFile('kami.json', '{}')), tmp: await works(writeFile('/tmp/kami-job-test', 'x')), root: process.getuid() === 0,
}, 'one')`)
	f.start()
	if job := f.ran(app); job.LastError != "" {
		t.Fatal(job.LastError)
	}
	record, err := f.store.GetRecord(t.Context(), app.ID, "seen", "one")
	if err != nil {
		t.Fatal(err)
	}
	var seen map[string]bool
	if err := json.Unmarshal(record.Value, &seen); err != nil {
		t.Fatal(err)
	}
	for what, worked := range seen {
		if want := what == "own" || what == "temporary"; worked != want {
			t.Errorf("%s: %v", what, worked)
		}
	}
	if len(seen) != 9 {
		t.Errorf("%s", record.Value)
	}
	if output, _ := exec.Command("pgrep", "-f", "^sleep 98765").Output(); strings.TrimSpace(string(output)) != "" {
		t.Error("a process outlived its job")
	}
}
