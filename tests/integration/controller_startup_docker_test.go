package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"kami/internal/controller"
	dockerapi "kami/thirdparty/docker"
)

func TestDockerControllerStartsWithLegacyAccountsWithoutChangingTheirData(t *testing.T) {
	if os.Getenv("RUN_DOCKER_INTEGRATION") != "1" {
		t.Skip("requires Docker and built Controller/Host images")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	docker := dockerapi.Client{}
	controllerImage := os.Getenv("HARNESS_TEST_CONTROLLER_IMAGE")
	if controllerImage == "" {
		controllerImage = "ghcr.io/danduma/kami-controller:latest"
	}
	hostImage := dockerFixtureConfig().Runtime.Image
	suffix := uuid.NewString()
	network, redisName, controllerName := "startup-"+suffix, "startup-redis-"+suffix, "startup-controller-"+suffix
	account := "startup-" + suffix
	volume := "kami-" + account + "-data"
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		if t.Failed() {
			logs, _ := docker.Run(cleanup, nil, "logs", controllerName)
			t.Logf("Controller logs: %s", logs)
		}
		// All names and the account volume are unique to this test.
		_, _ = docker.Run(cleanup, nil, "rm", "-f", "-v", controllerName)
		if ids, err := docker.Run(cleanup, nil, "ps", "-aq", "--filter", "volume="+volume); err == nil {
			for _, id := range strings.Fields(string(ids)) {
				_, _ = docker.Run(cleanup, nil, "rm", "-f", "-v", id)
			}
		}
		_, _ = docker.Run(cleanup, nil, "volume", "rm", volume)
		_, _ = docker.Run(cleanup, nil, "rm", "-f", "-v", redisName)
		_, _ = docker.Run(cleanup, nil, "network", "rm", network)
	})
	run := func(args ...string) []byte {
		t.Helper()
		out, err := docker.Run(ctx, nil, args...)
		if err != nil {
			t.Fatalf("docker %s: %v", args[0], err)
		}
		return out
	}
	run("network", "create", network)
	run("run", "--rm", "-d", "--name", redisName, "--network", network, "-p", "127.0.0.1::6379", "redis:8-alpine")
	address := strings.TrimSpace(string(run("port", redisName, "6379/tcp")))
	var store *controller.RedisStore
	for {
		var err error
		store, err = controller.OpenRedis(ctx, address)
		if err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(err)
		case <-time.After(50 * time.Millisecond):
		}
	}
	defer store.Close()
	// An invalid legacy main identity previously prevented the entire server
	// from starting and also failed the offline migration preflight.
	legacy := map[string]string{"desiredState": "stopped", "hostId": "", "hostToken": "", "hostEndpoint": "", "mainSessionId": "invalid-old-main", "llm": `{"endpoints":{}}`, "plugins": `{}`, "clients": `{}`}
	args := []string{"exec", redisName, "redis-cli", "HSET", "user:legacy"}
	for key, value := range legacy {
		args = append(args, key, value)
	}
	run(args...)
	run("run", "-d", "--name", controllerName, "--network", network,
		"--add-host", "host.docker.internal:host-gateway", "-p", "127.0.0.1::8080",
		"-v", "/var/run/docker.sock:/var/run/docker.sock",
		"-e", "REDIS_ADDR="+redisName+":6379", "-e", "CONTROLLER_CONTAINER=1",
		"-e", "HARNESS_RUNTIME=docker", "-e", "HOST_IMAGE="+hostImage, controllerImage,
		"serve", "--env-file", "/dev/null")
	base := "http://" + strings.TrimSpace(string(run("port", controllerName, "8080/tcp")))
	client := &http.Client{Timeout: 45 * time.Second}
	for deadline := time.Now().Add(15 * time.Second); ; {
		res, err := client.Get(base + "/readyz")
		if err == nil {
			res.Body.Close()
			if res.StatusCode == 200 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("Controller did not start with legacy data: %s", run("logs", controllerName))
		}
		time.Sleep(50 * time.Millisecond)
	}
	tokens := map[string]string{}
	call := func(method, path, user, body string, status int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, base+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if user != "" {
			req.Header.Set("Authorization", "Bearer "+tokens[user])
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != status {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		return data
	}
	signIn := func(path, user string, status int) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, "POST", base+path, strings.NewReader(fmt.Sprintf(`{"userId":%q,"password":"fixture password"}`, user)))
		if err != nil {
			t.Fatal(err)
		}
		if path == "/v1/session" { // Accounts are created as the web page does, without a token.
			req.Header.Set(controller.SessionTokenHeader, "token")
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var result controller.SignIn
		if err := json.NewDecoder(res.Body).Decode(&result); err != nil || res.StatusCode != status {
			t.Fatalf("%s for %s: %d %v", path, user, res.StatusCode, err)
		}
		tokens[user] = result.Token
	}
	signIn("/v1/session", "legacy", 403)
	run("exec", controllerName, "sh", "-c", "echo 'fixture password' | controller password --user legacy")
	signIn("/v1/session", "legacy", 200)
	if page := call("GET", "/", "", "", 200); !strings.Contains(string(page), "Kami") {
		t.Fatal("Web UI is unavailable")
	}
	for _, route := range []struct{ method, path string }{{"POST", "/v1/host/start"}, {"GET", "/v1/settings/models"}} {
		data := call(route.method, route.path, "legacy", "", 409)
		if !strings.Contains(string(data), "legacy_account_settings") {
			t.Fatalf("legacy failure has no account-specific reason: %s", data)
		}
	}
	call("GET", "/v1/host", "legacy", "", 200)
	call("POST", "/v1/host/start", "missing", "", 401)
	signIn("/v1/accounts", account, 201)
	signIn("/v1/session", account, 200)
	first := call("POST", "/v1/host/start", account, "", 200)
	call("GET", "/v1/settings/models", account, "", 200)
	call("POST", "/v1/host/stop", account, "", 204)
	status := call("GET", "/v1/host", account, "", 200)
	if !strings.Contains(string(status), `"status":"stopped"`) {
		t.Fatalf("cannot look up stopped account: %s", status)
	}
	second := call("POST", "/v1/host/start", account, "", 200)
	if string(first) != string(second) {
		t.Fatal("reopening a stopped account changed its main chat")
	}
	var preserved map[string]string
	if err := json.Unmarshal(run("exec", redisName, "redis-cli", "--json", "HGETALL", "user:legacy"), &preserved); err != nil {
		t.Fatal(err)
	}
	// The operator set a password above. Nothing else may differ.
	if !strings.HasPrefix(preserved["passwordHash"], "$argon2id$") {
		t.Fatal("the legacy account has no password hash")
	}
	delete(preserved, "passwordHash")
	if !reflect.DeepEqual(preserved, legacy) {
		t.Fatal("Controller changed legacy data without permission")
	}
}
