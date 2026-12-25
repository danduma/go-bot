package driver_test

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"reflect"
	"testing"

	"kami/internal/cliagents/driver"
	"kami/internal/testsupport/clifixture"
)

// A real child process exercises the signed-in discovery protocols without an
// account or a model call. The installed vendors are checked separately in Linux.
func TestModelCatalogProcess(t *testing.T) {
	cli := os.Getenv("KAMI_TEST_MODEL_CATALOG")
	if cli == "" {
		return
	}
	if cli == "opencode" {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			panic(err)
		}
		asked := 0
		fmt.Println("Listening on http://" + listener.Addr().String())
		_ = http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, password, _ := r.BasicAuth()
			if password != "catalog-password" {
				http.Error(w, "wrong request", http.StatusBadRequest)
				return
			}
			switch r.URL.Path {
			case "/api/model":
			case "/api/model/default":
				fmt.Fprint(w, `{"data":{"id":"model","providerID":"example"}}`)
				return
			default:
				http.Error(w, "wrong request", http.StatusBadRequest)
				return
			}
			if asked++; asked < 3 { // A new server has not loaded its list yet.
				fmt.Fprint(w, `{"data":[]}`)
				return
			}
			if asked < 6 { // Then it knows some of it.
				fmt.Fprint(w, `{"data":[{"id":"early","providerID":"example","name":"Early"}]}`)
				return
			}
			fmt.Fprint(w, `{"data":[{"id":"model","providerID":"example","name":"Example","variants":[{"id":"high"}]}]}`)
		}))
		os.Exit(0)
	}
	decoder := json.NewDecoder(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)
	initialized := false
	for {
		var request struct {
			ID     int
			Method string
			Params struct{ Cursor string }
		}
		if decoder.Decode(&request) != nil {
			os.Exit(0)
		}
		var result any
		switch request.Method {
		case "initialize":
			result = map[string]any{"userAgent": "catalog", "protocolVersion": 1}
		case "initialized":
			initialized = true
			continue
		case "model/list":
			if !initialized {
				panic("model/list before initialized")
			}
			if request.Params.Cursor == "" {
				result = map[string]any{"data": []any{map[string]any{"id": "first", "model": "first", "displayName": "First", "supportedReasoningEfforts": []any{map[string]string{"reasoningEffort": "high"}}}}, "nextCursor": "next"}
			} else if request.Params.Cursor == "next" {
				result = map[string]any{"data": []any{map[string]any{"id": "second", "model": "second", "displayName": "Second"}}}
			} else {
				panic("wrong cursor")
			}
		case "session/new":
			result = map[string]any{"sessionId": "catalog", "configOptions": []any{map[string]any{"id": "model", "category": "model", "type": "select", "currentValue": "first", "options": []any{map[string]string{"value": "first", "name": "First"}, map[string]string{"value": "second", "name": "Second"}}}}}
		case "session/set_config_option":
			result = map[string]any{"configOptions": []any{map[string]any{"id": "effort", "category": "thought_level", "options": []any{map[string]string{"value": "high"}}}}}
		default:
			panic(request.Method)
		}
		if err := encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result}); err != nil {
			os.Exit(1)
		}
	}
}

func TestModelCatalogProtocols(t *testing.T) {
	for _, cli := range []string{"codex", "agy", "opencode"} {
		t.Run(cli, func(t *testing.T) {
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			env := driver.Environment{Binary: executable, Arguments: []string{"-test.run=^TestModelCatalogProcess$"}, Variables: []string{"KAMI_TEST_MODEL_CATALOG=" + cli, "OPENCODE_SERVER_PASSWORD=catalog-password", driver.SessionVariable + "=catalog-session"}, Files: t.TempDir(), Programs: clifixture.Unconfined{}}
			models, err := driver.ReadModels(t.Context(), cli, env)
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, m := range models {
				ids = append(ids, m.ID)
			}
			want := []string{"first", "second"}
			if cli == "opencode" {
				want = []string{"example/model"}
			}
			if !reflect.DeepEqual(ids, want) {
				t.Fatalf("%v, want %v", ids, want)
			}
			if cli == "opencode" && !models[0].Default {
				t.Fatalf("no default: %v", models)
			}
			if !reflect.DeepEqual(models[0].Efforts, []string{"high"}) {
				t.Fatalf("efforts: %v", models)
			}
		})
	}
}
