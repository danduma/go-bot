package integration

import (
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"io"
	"kami/internal/accountsettings"
	"kami/internal/config"
	"kami/internal/credentials"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kami/internal/controller"
	dockerapi "kami/thirdparty/docker"
)

func TestDockerRedisUserSettingsMigrateToHostAndKeepInfrastructure(t *testing.T) {
	if os.Getenv("RUN_DOCKER_INTEGRATION") != "1" {
		t.Skip("requires Docker and the Redis image")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	docker := dockerapi.Client{}
	output, err := docker.Run(ctx, nil, "run", "--rm", "-d", "-p", "127.0.0.1::6379", "redis:8-alpine")
	if err != nil {
		t.Fatal(err)
	}
	container := strings.TrimSpace(string(output))
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_, _ = docker.Run(cleanup, nil, "rm", "-f", container)
	})
	output, err = docker.Run(ctx, nil, "port", container, "6379/tcp")
	if err != nil {
		t.Fatal(err)
	}
	address := strings.TrimSpace(string(output))
	var store *controller.RedisStore
	for store == nil {
		store, err = controller.OpenRedis(ctx, address)
		if err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
	defer store.Close()
	if err = store.Create(ctx, "plugin-fixture", controller.Account{DesiredState: "stopped"}); err != nil {
		t.Fatal(err)
	}

	main := uuid.NewString()
	raw := map[string]string{"mainSessionId": main, "llm": `{"endpoints":{}}`, "sessionModels": `{}`, "modelRevision": "7", "plugins": `{"packages":{"@kami/plugin-officecli":{"catalogId":"officecli","version":"0.1.0","enabled":true}}}`, "webSearch": `{"provider":"brave","entries":{"brave":{"apiKey":"migration-search-fixture"}}}`, "imageGeneration": `{}`, "proactive": `{"enabled":false}`}
	raw["desiredState"] = "stopped"
	raw["hostId"] = "existing-runtime"
	raw["hostToken"] = "existing-private-transport"
	raw["hostEndpoint"] = ""
	raw["clients"] = `{}`
	args := []string{"exec", container, "redis-cli", "HSET", "user:plugin-fixture"}
	for k, v := range raw {
		args = append(args, k, v)
	}
	if _, err := docker.Run(ctx, nil, args...); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckHostStart(ctx, "plugin-fixture"); err == nil {
		t.Fatal("legacy account would start before its settings are available")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "plugin-fixture", ".dsh"), 0700); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Runtime.Provider = "eci"
	cfg.Storage.Type = "nas"
	options := controller.MigrationOptions{User: "plugin-fixture", NASRoot: root, Output: io.Discard}
	if err := store.MigrateUserSettings(ctx, cfg, options); err != nil {
		t.Fatal("dry-run", err)
	}
	if _, err := os.Stat(filepath.Join(root, "plugin-fixture", ".dsh", "storages", "account.json")); !os.IsNotExist(err) {
		t.Fatal("dry-run wrote account settings")
	}
	options.Apply = true
	if err := store.MigrateUserSettings(ctx, cfg, options); err != nil {
		t.Fatal("apply", err)
	}
	if err := store.MigrateUserSettings(ctx, cfg, options); err != nil {
		t.Fatal("repeat", err)
	}
	if err := store.CheckHostStart(ctx, "plugin-fixture"); err != nil {
		t.Fatal(err)
	}
	output, err = docker.Run(ctx, nil, "exec", container, "redis-cli", "--json", "HGETALL", "user:plugin-fixture")
	if err != nil {
		t.Fatal(err)
	}
	var actual map[string]string
	if err := json.Unmarshal(output, &actual); err != nil {
		t.Fatal(err)
	}
	if len(actual) != 5 {
		t.Fatalf("Redis retained %d fields", len(actual))
	}
	for _, key := range []string{"desiredState", "hostId", "hostToken", "hostEndpoint", "clients"} {
		if actual[key] != raw[key] {
			t.Fatalf("changed infrastructure field %s", key)
		}
	}
	secrets, err := credentials.Open(filepath.Join(root, "plugin-fixture", ".dsh", credentials.Filename), credentials.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer secrets.Close()
	account, err := accountsettings.Open(filepath.Join(root, "plugin-fixture", ".dsh", "storages", "account.json"), "plugin-fixture", secrets)
	if err != nil {
		t.Fatal(err)
	}
	if account.Snapshot().MainSessionID != main || !account.Snapshot().Plugins.Packages["@kami/plugin-officecli"].Enabled || account.ProviderSettings(false).Entries["brave"].APIKey != "migration-search-fixture" {
		t.Fatal("migration changed business settings")
	}
}
