package hostruntime

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"kami/harness/agent"
	"kami/harness/assembly"
	sessionformat "kami/harness/session"
)

func TestTopicAdmissionMetadataIsDurableForTextMultipartAndSteering(t *testing.T) {
	for _, mode := range []string{"text", "message", "steer"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			header := sessionformat.Header{Type: "session", Version: sessionformat.Version, ID: "admission", CreatedAt: 1, CWD: root}
			store := sessionformat.FileStore{Root: filepath.Join(root, "sessions"), ProjectCWD: root, Claim: (&sessionformat.ProcessClaims{}).Acquire}
			journal, err := store.Create(t.Context(), header)
			if err != nil {
				t.Fatal(err)
			}
			live, err := sessionformat.NewLiveSession(header, journal)
			if err != nil {
				t.Fatal(err)
			}
			// Construct the real admission pipeline without starting its model driver.
			loop, err := agent.NewNativeLoop(live, nativeRuntimeModel{}, "test", "test", "Test", nil, 2, 2)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			runtime := &NativeRuntime{live: &assembly.NativeLive{Session: live, Agent: loop}, PrepareUserMessage: func(_ context.Context, raw []byte) ([]byte, error) {
				calls++
				var message map[string]json.RawMessage
				if err := json.Unmarshal(raw, &message); err != nil {
					return nil, err
				}
				var source map[string]json.RawMessage
				if err := json.Unmarshal(message["source"], &source); err != nil {
					return nil, err
				}
				source["topics"] = json.RawMessage(`["work"]`)
				message["source"], err = json.Marshal(source)
				if err != nil {
					return nil, err
				}
				return json.Marshal(message)
			}}
			raw := []byte(`{"id":"fixture","role":"user","source":{"kind":"user"},"content":[{"type":"text","text":"@Work"},{"type":"image","url":"synthetic.png"}]}`)
			switch mode {
			case "text":
				_, err = runtime.SubmitText(t.Context(), "@Work")
			case "message":
				_, err = runtime.SubmitMessage(t.Context(), raw)
			case "steer":
				_, err = runtime.DeliverMessage(t.Context(), raw)
			}
			if err != nil || calls != 1 {
				t.Fatalf("admission: calls=%d err=%v", calls, err)
			}
			if err := live.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, artifact, err := store.Open(t.Context(), header.ID)
			if err != nil {
				t.Fatal(err)
			}
			restored, err := sessionformat.RestoreLiveSession(artifact, reopened)
			if err != nil {
				t.Fatal(err)
			}
			defer restored.Close()
			inbox := restored.Inbox()
			messages := append(inbox.NextTurn, inbox.NextStep...)
			if len(messages) != 1 {
				t.Fatalf("durable inbox: %+v", inbox)
			}
			var message struct {
				Source  struct{ Topics []string }
				Content []struct{ Type, Text, URL string }
			}
			if err := json.Unmarshal(messages[0], &message); err != nil {
				t.Fatal(err)
			}
			if len(message.Source.Topics) != 1 || message.Source.Topics[0] != "work" || message.Content[0].Text != "@Work" {
				t.Fatalf("metadata/content lost: %+v", message)
			}
			if mode != "text" && (len(message.Content) != 2 || message.Content[1].URL != "synthetic.png") {
				t.Fatalf("attachment lost: %+v", message)
			}
		})
	}
}
