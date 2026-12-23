package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/harness/interaction"
	"kami/internal/config"
	"kami/plugin"
)

// Opt-in production Host evaluation. Standard directly builds and verifies
// Spaces with real model responses. The evaluation supplies isolated data
// and a model relay; native Responses endpoints require no protocol translation.
func TestDockerSpaceStandardRealModel(t *testing.T) {
	evaluationStartedAt := time.Now().UTC().Format(time.RFC3339Nano)
	endpoint := os.Getenv("SPACE_REAL_AGENT_ENDPOINT")
	output := os.Getenv("SPACE_REAL_AGENT_OUTPUT")
	arm := os.Getenv("SPACE_REAL_AGENT_ARM")
	if os.Getenv("RUN_DOCKER_INTEGRATION") != "1" || endpoint == "" || output == "" {
		t.Skip("requires an explicitly authorized real model proxy and built Host image")
	}
	if arm == "" {
		arm = "design-md"
	}
	if !filepath.IsAbs(output) || arm != "design-md" {
		t.Fatal("absolute output and design-md arm required")
	}
	if err := os.MkdirAll(output, 0700); err != nil {
		t.Fatal(err)
	}
	modelID := os.Getenv("SPACE_REAL_AGENT_MODEL")
	if modelID == "" {
		modelID = "deepseek-v4.1-flash"
	}
	specPath := os.Getenv("SPACE_REAL_AGENT_SPEC")
	if !filepath.IsAbs(specPath) {
		t.Fatal("absolute SPACE_REAL_AGENT_SPEC required")
	}
	var spec realSpaceEvalSpec
	b, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatal("read the prepared Space evaluation spec", err)
	}
	if err := json.Unmarshal(b, &spec); err != nil {
		t.Fatal("decode the prepared Space evaluation spec", err)
	}
	if err := spec.validate(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Minute)
	defer cancel()
	upstream, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	clientToken := uuid.NewString()
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	relay := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+clientToken {
			http.Error(w, "unauthorized", 401)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	relay.Listener = listener
	relay.Start()
	defer relay.Close()
	c := dockerFixtureConfig()
	c.Model.Main = config.MainModel{Provider: "custom", Name: modelID, Protocol: "responses", BaseURL: fmt.Sprintf("http://host.docker.internal:%d", listener.Addr().(*net.TCPAddr).Port), Auth: "bearer", APIKey: clientToken, ContextWindow: config.ModelContextWindow}
	manager := newFixtureManager(t, c)
	seedFixtureAccount(t, ctx, c, manager.account, c.Model.Main, plugin.Settings{}.Clone())

	defer func() {
		cleanup, done := context.WithTimeout(context.Background(), 20*time.Second)
		defer done()
		if err := manager.Delete(cleanup); err != nil {
			t.Error(err)
		}
	}()
	var chat struct{ SessionID string }
	var resume struct{ ChatSessionID, SpaceID string }
	resumeFrom := os.Getenv("SPACE_REAL_AGENT_RESUME")
	if resumeFrom != "" {
		b, err := os.ReadFile(filepath.Join(resumeFrom, "run.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(b, &resume); err != nil {
			t.Fatal(err)
		}
		archive := filepath.Join(t.TempDir(), "resume.tar")
		helper := os.Getenv("SPACE_REAL_AGENT_RESTORE_SCRIPT")
		if !filepath.IsAbs(helper) {
			t.Fatal("absolute restore helper required")
		}
		restoreArgs := []string{helper, resumeFrom, resume.ChatSessionID, archive}
		if os.Getenv("SPACE_REAL_AGENT_OFFLOAD_OLD_IMAGES") == "1" {
			restoreArgs = append(restoreArgs, "--offload-images")
		}
		command := exec.CommandContext(ctx, "/usr/bin/python3", restoreArgs...)
		if result, err := command.CombinedOutput(); err != nil {
			t.Fatalf("restore evidence: %s %v", result, err)
		}
		volume := "kami-" + manager.account + "-data"
		file, err := os.Open(archive)
		if err != nil {
			t.Fatal(err)
		}
		command = exec.CommandContext(ctx, "docker", "run", "--rm", "-i", "--entrypoint", "sh", "-v", volume+":/root/harness", c.Runtime.Image, "-c", "tar -x -C /root/harness")
		command.Stdin = file
		result, err := command.CombinedOutput()
		file.Close()
		if err != nil {
			t.Fatalf("seed isolated volume: %s %v", result, err)
		}
		chat.SessionID = resume.ChatSessionID
	}

	if err := manager.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(manager.Handler())
	defer server.Close()
	call := func(method, path string, value any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if value != nil {
			b, _ := json.Marshal(value)
			reader = bytes.NewReader(b)
		}
		r, _ := http.NewRequestWithContext(ctx, method, server.URL+path, reader)
		r.Header.Set("Content-Type", "application/json")
		response, err := server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		b, _ := io.ReadAll(response.Body)
		if response.StatusCode != want {
			t.Fatalf("%s %s: %d %.1000s", method, path, response.StatusCode, b)
		}
		return b
	}
	if chat.SessionID == "" {
		if err := json.Unmarshal(call("POST", "/v1/sessions", nil, 201), &chat); err != nil || chat.SessionID == "" {
			t.Fatal("create evaluation conversation", err)
		}
	}
	call("POST", "/v1/settings/plugins/packages", map[string]any{"pluginId": "agent-browser"}, 200)
	call("PUT", "/v1/settings/plugins/packages/%40kami%2Fplugin-agent-browser", map[string]any{"enabled": true}, 200)
	// References come from the Host image shared directory. The evaluation
	// does not install or inject design Skills.
	var space struct {
		ID        string
		Published bool
	}
	if !spec.Fresh {
		json.Unmarshal(call("POST", "/v1/spaces", map[string]any{"title": spec.Title}, 200), &space)
		call("PUT", "/v1/spaces/"+space.ID+"/data", map[string]any{"value": spec.Data}, 200)
	}
	if resumeFrom != "" {
		space.ID = resume.SpaceID
	}
	prompt := realSpaceEvalPrompt(spec, space.ID)
	if resumeFrom != "" {
		prompt = "继续完成刚才的 Space，让我能实际打开使用。"
		if spec.Language == "en" {
			prompt = "Please finish the Space we were making so I can open and use it."
		}
	}
	if resumeFrom != "" && os.Getenv("SPACE_REAL_AGENT_CONTINUATION") != "" {
		prompt = os.Getenv("SPACE_REAL_AGENT_CONTINUATION")
	}
	if resumeFrom != "" {
		call("PUT", "/v1/sessions/"+chat.SessionID+"/model", map[string]string{"endpointId": "fixture", "modelId": modelID}, 200)
	}

	var baseline uint64
	if resumeFrom != "" {
		baseline = realSpaceJournalSeq(manager.Journal(t, ctx, chat.SessionID))
	}

	call("POST", "/v1/sessions/"+chat.SessionID+"/messages", map[string]any{"content": prompt}, 202)
	manifest := map[string]any{"kind": spec.Kind, "spec": specPath, "arm": arm, "chatSessionId": chat.SessionID, "spaceId": space.ID, "model": modelID, "prompt": prompt, "resumeFrom": resumeFrom, "startedAt": evaluationStartedAt, "provider": os.Getenv("SPACE_REAL_AGENT_PROVIDER"), "baseline": baseline}
	b, _ = json.MarshalIndent(manifest, "", "  ")
	os.WriteFile(filepath.Join(output, "run.json"), b, 0600)
	// Keep the real journal as evidence, including any failure or early ending.
	defer func() {
		cleanup, done := context.WithTimeout(context.Background(), 25*time.Second)
		defer done()
		if space.ID != "" {
			for name, suffix := range map[string]string{"application.json": "/application", "data-final.json": "/data"} {
				request, _ := http.NewRequestWithContext(cleanup, "GET", server.URL+"/v1/spaces/"+space.ID+suffix, nil)
				if response, err := server.Client().Do(request); err == nil {
					body, _ := io.ReadAll(response.Body)
					response.Body.Close()
					if response.StatusCode == 200 {
						os.WriteFile(filepath.Join(output, name), body, 0600)
						if name == "application.json" {
							var published struct{ HTML string }
							json.Unmarshal(body, &published)
							os.WriteFile(filepath.Join(output, "application-entry.html"), []byte(published.HTML), 0600)
						}
					}
				}
			}
		}

		for name, sid := range map[string]string{"conversation": chat.SessionID} {
			b := manager.Journal(t, cleanup, sid)
			os.WriteFile(filepath.Join(output, name+".jsonl"), b, 0600)
			{
				for _, line := range bytes.Split(b, []byte("\n")) {
					var event struct {
						Type string
						Data struct {
							Message struct {
								Content []struct {
									Type       string
									Attachment struct {
										ID   string `json:"attachmentId"`
										Name string
									}
								}
							}
						}
					}
					if json.Unmarshal(line, &event) != nil || event.Type != "tool/result" {
						continue
					}
					for _, part := range event.Data.Message.Content {
						if part.Type != "image" || !strings.HasPrefix(part.Attachment.ID, "sha256:") {
							continue
						}
						digest := strings.TrimPrefix(part.Attachment.ID, "sha256:")
						if len(digest) != 64 {
							continue
						}
						object := manager.Exec(t, cleanup, "node", "-e", `const fs=require('fs');if(fs.existsSync(process.argv[1]))process.stdout.write(fs.readFileSync(process.argv[1]))`, "/root/harness/.dsh/attachments/v1/objects/"+digest[:2]+"/"+digest)
						if fmt.Sprintf("%x", sha256.Sum256(object)) != digest {
							continue
						}
						os.MkdirAll(filepath.Join(output, "image-objects"), 0700)
						os.WriteFile(filepath.Join(output, "image-objects", digest), object, 0600)
						if bytes.HasPrefix(object, []byte("\x89PNG")) {
							os.WriteFile(filepath.Join(output, name+"-inspected-"+filepath.Base(part.Attachment.Name)), object, 0600)
						}
					}
				}
			}

		}
		if spec.Natural {
			database := manager.Exec(t, cleanup, "python3", "-c", `import sqlite3,tempfile,os,sys
fd,p=tempfile.mkstemp(suffix='.sqlite');os.close(fd)
try:
 src=sqlite3.connect('file:'+sys.argv[1]+'?mode=ro',uri=True);dst=sqlite3.connect(p)
 src.backup(dst);dst.close();src.close()
 with open(p,'rb') as f:sys.stdout.buffer.write(f.read())
finally:os.unlink(p)
`, "/root/harness/.dsh/spaces/spaces.sqlite")
			if bytes.HasPrefix(database, []byte("SQLite format 3")) {
				os.WriteFile(filepath.Join(output, "host-spaces.sqlite"), database, 0600)
				saveSpaceApplicationFiles(t, manager, cleanup, output)
			}
		}

		manifest["finishedAt"] = time.Now().UTC().Format(time.RFC3339Nano)
		b, _ := json.MarshalIndent(manifest, "", "  ")
		os.WriteFile(filepath.Join(output, "run.json"), b, 0600)

		for _, name := range []string{"phone.png", "editor.png", "design-review.md"} {
			file := manager.Exec(t, cleanup, "sh", "-ec", `if [ -f "$1/$2" ]; then cat "$1/$2"; fi`, "sh", "/root/harness/workspaces/"+chat.SessionID, name)
			if bytes.HasPrefix(file, []byte("\x89PNG")) || (name == "design-review.md" && len(file) > 0) {
				os.WriteFile(filepath.Join(output, name), file, 0600)
			}
		}
	}()
	deadline := time.Now().Add(25 * time.Minute)
	finished := false
	answeredQuestions := map[string]bool{}
	completionFollowups := 0
	for time.Now().Before(deadline) {
		if space.ID == "" {
			var spaces []struct {
				ID        string
				Published bool
			}
			json.Unmarshal(call("GET", "/v1/spaces", nil, 200), &spaces)
			for _, candidate := range spaces {
				if candidate.ID != "" {
					space.ID, space.Published = candidate.ID, candidate.Published
					manifest["spaceId"] = space.ID
					b, _ = json.MarshalIndent(manifest, "", "  ")
					os.WriteFile(filepath.Join(output, "run.json"), b, 0600)
					break
				}
			}
		} else {
			json.Unmarshal(call("GET", "/v1/spaces/"+space.ID, nil, 200), &space)
		}
		if spec.Natural {
			var pending struct {
				Questions []interaction.Pending `json:"questions"`
			}
			json.Unmarshal(call("GET", "/v1/sessions/"+chat.SessionID+"/questions", nil, 200), &pending)
			for _, question := range pending.Questions {
				if question.Approval != nil || answeredQuestions[question.CallID] {
					continue
				}
				response := "先做一个简单实用的版本，细节你来决定就好。"
				if spec.Language == "en" {
					response = "Please make a simple, useful first version. You can choose the details."
				}
				answer := interaction.Answer{}
				for _, item := range question.Questions {
					answer.Answers = append(answer.Answers, interaction.AnswerItem{ID: item.ID, Selected: []string{}, Custom: &response})
				}
				call("POST", "/v1/sessions/"+chat.SessionID+"/questions/"+question.CallID+"/answer", answer, 204)
				b, _ := json.MarshalIndent(map[string]any{"question": question, "answer": answer}, "", "  ")
				os.WriteFile(filepath.Join(output, "clarification-"+question.CallID+".json"), b, 0600)
				answeredQuestions[question.CallID] = true
			}
		}

		journal := manager.Journal(t, ctx, chat.SessionID)
		os.WriteFile(filepath.Join(output, "conversation-live.jsonl"), journal, 0600)
		currentJournal := realSpaceJournalAfter(journal, baseline)
		if err := realSpaceTurnFailure(currentJournal); err != nil {
			t.Fatal("Standard Agent", err)
		}
		if space.Published && realSpaceTurnEnded(currentJournal) {
			preview, vision := false, false
			for _, line := range bytes.Split(journal, []byte("\n")) {
				var event struct {
					Type string
					Data struct {
						Name      string
						Arguments string
					}
				}
				if json.Unmarshal(line, &event) != nil || event.Type != "tool/call" {
					continue
				}
				if event.Data.Name == "readimage" {
					vision = true
				}
				var args struct{ Command string }
				if event.Data.Name == "shellexecute" && json.Unmarshal([]byte(event.Data.Arguments), &args) == nil && strings.Contains(args.Command, "agent-browser") {
					preview = true
				}
			}
			if !bytes.Contains(journal, []byte("agent-browser")) || !preview || !vision {
				if spec.Fresh {
					t.Log("Agent chose not to perform a full preview/browser pass; independent client review follows")
				} else {
					t.Fatal("real agent omitted preview/browser verification")
				}
			}
			evidence, err := collectSpaceSkillEvidence(journal)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := json.MarshalIndent(evidence, "", "  ")
			os.WriteFile(filepath.Join(output, "skill-evidence.json"), b, 0600)

			finished = true
			break
		}
		if realSpaceTurnEnded(currentJournal) && !space.Published {
			if !spec.Fresh {
				t.Fatal("Standard Agent ended without publishing; see actual journal")
			}
			ordinary := realSpaceJournalAfter(manager.Journal(t, ctx, chat.SessionID), baseline)
			if realSpaceTurnEnded(ordinary) {
				if completionFollowups >= 2 {
					t.Fatal("Standard Agent has not published after completion follow-ups")
				}
				followup := "继续完成这个 Space，让我能实际打开使用。"
				if spec.Language == "en" {
					followup = "Please finish the Space so I can open and use it."
				}
				call("POST", "/v1/sessions/"+chat.SessionID+"/messages", map[string]any{"content": followup}, 202)
				completionFollowups++
				os.WriteFile(filepath.Join(output, fmt.Sprintf("completion-followup-%d.txt", completionFollowups)), []byte(followup), 0600)
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(3 * time.Second):
		}
	}
	if !finished {
		t.Fatal("Standard Agent did not finish publication and preview checks within evaluation budget")
	}
	journal := realSpaceJournalAfter(manager.Journal(t, ctx, chat.SessionID), baseline)
	if !bytes.Contains(journal, []byte(`"name":"space"`)) || bytes.Contains(journal, []byte(`"name":"space_agent"`)) {
		t.Fatal("Standard did not build the Space directly")
	}

	release := call("GET", "/v1/spaces/"+space.ID+"/application", nil, 200)
	os.WriteFile(filepath.Join(output, "application.json"), release, 0600)
	var published struct{ HTML string }
	json.Unmarshal(release, &published)
	os.WriteFile(filepath.Join(output, "application-entry.html"), []byte(published.HTML), 0600)
	os.WriteFile(filepath.Join(output, "data-final.json"), call("GET", "/v1/spaces/"+space.ID+"/data", nil, 200), 0600)
	if spec.Natural {
		// Retain the actual Host database, including compressed business JSON, for independent client checks. Application files
		// are retained separately, for independent client checks after the disposable Host ends.
		database := manager.Exec(t, ctx, "python3", "-c", `import sqlite3,tempfile,os,sys
fd,p=tempfile.mkstemp(suffix='.sqlite');os.close(fd)
try:
 src=sqlite3.connect('file:'+sys.argv[1]+'?mode=ro',uri=True);dst=sqlite3.connect(p)
 src.backup(dst);dst.close();src.close()
 with open(p,'rb') as f:sys.stdout.buffer.write(f.read())
finally:os.unlink(p)
`, "/root/harness/.dsh/spaces/spaces.sqlite")
		if !bytes.HasPrefix(database, []byte("SQLite format 3")) {
			t.Fatal("Host database snapshot is invalid")
		}
		saveSpaceApplicationFiles(t, manager, ctx, output)
		if err := os.WriteFile(filepath.Join(output, "host-spaces.sqlite"), database, 0600); err != nil {
			t.Fatal(err)
		}
		journal := manager.Journal(t, ctx, chat.SessionID)
		imageIndex := 0
		for _, line := range bytes.Split(journal, []byte("\n")) {
			var event struct {
				Type string
				Data struct{ Name, Arguments string }
			}
			if json.Unmarshal(line, &event) != nil || event.Type != "tool/call" || event.Data.Name != "readimage" {
				continue
			}
			var args struct {
				FilePath string `json:"file_path"`
			}
			if json.Unmarshal([]byte(event.Data.Arguments), &args) != nil || !strings.HasPrefix(args.FilePath, "/root/harness/workspaces/"+chat.SessionID+"/") {
				continue
			}
			file := manager.Exec(t, ctx, "node", "-e", `const fs=require('fs');if(fs.existsSync(process.argv[1]))process.stdout.write(fs.readFileSync(process.argv[1]))`, args.FilePath)
			if bytes.HasPrefix(file, []byte("\x89PNG")) {
				imageIndex++
				os.WriteFile(filepath.Join(output, fmt.Sprintf("inspected-%02d-%s", imageIndex, filepath.Base(args.FilePath))), file, 0600)
			}
		}
	}
	for _, name := range []string{"phone.png", "editor.png"} {
		if spec.Natural {
			break // The user's brief does not prescribe screenshot filenames.
		}
		file := manager.Exec(t, ctx, "sh", "-ec", `if [ -f "$1/$2" ]; then cat "$1/$2"; fi`, "sh", "/root/harness/workspaces/"+chat.SessionID, name)
		if !strings.HasPrefix(string(file), "\x89PNG") {
			t.Fatalf("actual Standard Agent did not save %s", name)
		}
		os.WriteFile(filepath.Join(output, name), file, 0600)
	}
	if script := os.Getenv("SPACE_REAL_AGENT_BROWSER"); script != "" {
		clientOutput := filepath.Join(output, "client")
		if err := os.MkdirAll(clientOutput, 0700); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(ctx, "node", script)
		cmd.Env = append(os.Environ(), "SPACE_DESIGN_EVAL_SPEC="+specPath, "SPACE_DESIGN_EVAL_OUTPUT="+clientOutput, "SPACES_BACKEND="+server.URL, "SPACES_ID="+space.ID)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			t.Fatal("actual writable client interaction evaluation", err)
		}
	}
	t.Logf("Real Standard Agent → Space tool → publication; independent client evidence: %s", output)
}
