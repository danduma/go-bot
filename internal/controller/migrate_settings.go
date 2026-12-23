package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/redis/go-redis/v9"
	"kami/internal/accountsettings"
	"kami/internal/config"
	dock "kami/providers/runtime/docker"
)

type MigrationOptions struct {
	User       string
	All, Apply bool
	NASRoot    string // Existing mount of the deployment's /kami account root.
	Output     io.Writer
}

// MigrateUserSettings is an offline command, never part of normal serving.
// Operators must stop all Controller writers and wait for/stop the old Hosts.
func (s *RedisStore) MigrateUserSettings(ctx context.Context, c config.Config, options MigrationOptions) error {
	if options.Output == nil {
		options.Output = io.Discard
	}
	if options.User != "" && options.All {
		return errors.New("choose --user or --all")
	}
	if options.Apply && options.User == "" && !options.All {
		return errors.New("apply requires --user or --all")
	}
	var users []string
	if options.User != "" {
		if !userName.MatchString(options.User) {
			return errInvalidAccount
		}
		users = []string{options.User}
	} else {
		var cursor uint64
		for {
			keys, next, err := s.client.Scan(ctx, cursor, accountPrefix+"*", 100).Result()
			if err != nil {
				return err
			}
			for _, key := range keys {
				id := strings.TrimPrefix(key, accountPrefix)
				if userName.MatchString(id) {
					users = append(users, id)
				}
			}
			cursor = next
			if cursor == 0 {
				break
			}
		}
	}
	sort.Strings(users)
	// Validate every account before the first write when migrating a batch.
	if options.Apply {
		for _, user := range users {
			if _, err := s.migrateUser(ctx, c, user, options, false); err != nil {
				return fmt.Errorf("%s: %w", user, err)
			}
		}
	}
	for _, user := range users {
		result, err := s.migrateUser(ctx, c, user, options, options.Apply)
		if err != nil {
			return fmt.Errorf("%s: %w", user, err)
		}
		if err := json.NewEncoder(options.Output).Encode(result); err != nil {
			return err
		}
	}
	return nil
}

func (s *RedisStore) migrateUser(ctx context.Context, c config.Config, user string, options MigrationOptions, apply bool) (accountsettings.MigrationResult, error) {
	var result accountsettings.MigrationResult
	key := accountPrefix + user
	values, err := s.client.HGetAll(ctx, key).Result()
	if err != nil {
		return result, err
	}
	if _, ok := values["desiredState"]; !ok {
		return result, ErrAccountNotFound
	}
	fields := map[string]string{}
	for _, name := range accountsettings.LegacyFields {
		if v, ok := values[name]; ok {
			fields[name] = v
		}
	}
	if c.Runtime.Provider == "docker" {
		volume := dock.DataVolumeName(user)
		// `docker run --mount` would create a missing volume. Inspect first.
		if err := exec.CommandContext(ctx, "docker", "volume", "inspect", volume).Run(); err != nil {
			return result, errors.New("existing account volume is unavailable")
		}
		// Docker labels identify this account across all run IDs. Refuse writes
		// while any old Host can still change the same files.
		if apply {
			out, err := exec.CommandContext(ctx, "docker", "ps", "--filter", "volume="+volume, "--format", "{{.ID}}").Output()
			if err != nil {
				return result, errors.New("could not check account volume activity")
			}
			if strings.TrimSpace(string(out)) != "" {
				return result, errors.New("stop account Hosts before applying migration")
			}
		}
		input, _ := json.Marshal(fields)
		args := []string{"run", "--rm", "-i", "--network", "none", "--mount", "type=volume,source=" + volume + ",target=/root/harness", "--entrypoint", "/usr/local/bin/host", c.Runtime.Image, "migrate-user-settings", "--user", user}
		if apply {
			args = append(args, "--apply")
		} else {
			args = append(args, "--dry-run")
		}
		cmd := exec.CommandContext(ctx, "docker", args...)
		cmd.Stdin = bytes.NewReader(input)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			// The helper emits controlled validation errors, never source data.
			message := strings.TrimSpace(stderr.String())
			if len(message) > 512 {
				message = "migration helper failed"
			}
			return result, fmt.Errorf("volume migration failed: %s", message)
		}
		if json.Unmarshal(out, &result) != nil {
			return result, errors.New("invalid migration helper response")
		}
	} else if c.Storage.Type == "nas" {
		if !filepath.IsAbs(options.NASRoot) {
			return result, errors.New("NAS migration requires --nas-root pointing to the existing /kami mount")
		}
		result, err = accountsettings.Migrate(ctx, filepath.Join(options.NASRoot, user, ".dsh"), user, fields, apply)
		if err != nil {
			return result, err
		}
	} else {
		return result, errors.New("migration requires an existing persistent Docker volume or NAS mount")
	}
	if result.UserID != user {
		return result, errors.New("migration helper identity mismatch")
	}
	if !apply {
		return result, nil
	}
	if result.Status != "verified" && result.Status != "already-migrated" {
		return result, errors.New("migration was not verified")
	}
	// A legacy writer racing the maintenance command must never lose its update.
	err = s.watch(ctx, []string{key}, func(tx *redis.Tx) error {
		current, err := tx.HGetAll(ctx, key).Result()
		if err != nil {
			return err
		}
		actual := map[string]string{}
		for _, name := range accountsettings.LegacyFields {
			if v, ok := current[name]; ok {
				actual[name] = v
			}
		}
		if !reflect.DeepEqual(fields, actual) {
			return errors.New("legacy settings changed during migration; stop Controller writers and retry")
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error { pipe.HDel(ctx, key, accountsettings.LegacyFields...); return nil })
		return err
	})
	return result, err
}

// Keep direct environment access out of the Host's production dependencies.
func RedisAddress() string {
	if address := os.Getenv("REDIS_ADDR"); address != "" {
		return address
	}
	return "127.0.0.1:6379"
}
