package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"kami/internal/accountsettings"

	"github.com/redis/go-redis/v9"
)

var ErrAccountNotFound = errors.New("account not found")
var ErrAccountExists = errors.New("account already exists")
var ErrLegacyAccountSettings = errors.New("legacy_account_settings")

type Account struct {
	DesiredState string `json:"desiredState"`
	HostID       string `json:"hostId,omitempty"`
	HostToken    string `json:"hostToken,omitempty"`
	HostEndpoint string `json:"hostEndpoint,omitempty"`
	// PasswordHash is written by Create and SetPassword; Save leaves it alone.
	PasswordHash string `json:"-"`
}
type AccountStore interface {
	UpdateClientPresence(context.Context, string, ClientUpdate) error
	ClientDevices(context.Context, string, int64) ([]ClientDevice, error)
	Create(context.Context, string, Account) error
	Get(context.Context, string) (Account, error)
	Save(context.Context, string, Account) error
	CheckHostStart(context.Context, string) error
	SetPassword(ctx context.Context, id, hash string) error
	SaveSession(ctx context.Context, key string, session Session) error
	Session(ctx context.Context, key string) (Session, error)
	AppSession(ctx context.Context, access string) (Session, error)
	DeleteSession(ctx context.Context, key string) error
	// CountSignIn records an attempt and returns how many were made recently.
	CountSignIn(ctx context.Context, id string) (int64, error)
	ClearSignIns(ctx context.Context, id string) error
	SavePairing(ctx context.Context, key string, pairing Pairing, lifetime time.Duration) error
	// TakePairing removes the pairing it returns, so a code works once.
	TakePairing(ctx context.Context, key string) (Pairing, error)
}

const accountPrefix = "user:"

type RedisStore struct{ client *redis.Client }

func OpenRedis(ctx context.Context, address string) (*RedisStore, error) {
	client := redis.NewClient(&redis.Options{Addr: address, Protocol: 2})
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, err
	}
	return &RedisStore{client: client}, nil
}

func (s *RedisStore) Close() error { return s.client.Close() }

func (a Account) hostFields() []any {
	return []any{"desiredState", a.DesiredState, "hostId", a.HostID, "hostToken", a.HostToken, "hostEndpoint", a.HostEndpoint}
}

func (s *RedisStore) Create(ctx context.Context, id string, record Account) error {
	fields := record.hostFields()
	if record.PasswordHash != "" {
		fields = append(fields, passwordField, record.PasswordHash)
	}
	key := accountPrefix + id
	return s.watch(ctx, []string{key}, func(tx *redis.Tx) error {
		exists, err := tx.Exists(ctx, key).Result()
		if err != nil {
			return err
		}
		if exists != 0 {
			return ErrAccountExists
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.HSet(ctx, key, fields...)
			return nil
		})
		return err
	})
}

func (s *RedisStore) Get(ctx context.Context, id string) (Account, error) {
	fields, err := s.client.HMGet(ctx, accountPrefix+id, "desiredState", "hostId", "hostToken", "hostEndpoint", passwordField).Result()
	if err != nil {
		return Account{}, err
	}
	if fields[0] == nil {
		return Account{}, ErrAccountNotFound
	}
	return Account{DesiredState: redisString(fields[0]), HostID: redisString(fields[1]), HostToken: redisString(fields[2]), HostEndpoint: redisString(fields[3]), PasswordHash: redisString(fields[4])}, nil
}

func (s *RedisStore) Save(ctx context.Context, id string, record Account) error {
	return s.client.HSet(ctx, accountPrefix+id, record.hostFields()...).Err()
}

// CheckHostStart reads only this account's field names, never old credentials.
// Legacy accounts remain observable and stoppable without blocking Controller.
func (s *RedisStore) CheckHostStart(ctx context.Context, id string) error {
	names, err := s.client.HKeys(ctx, accountPrefix+id).Result()
	if err != nil {
		return err
	}
	for _, name := range names {
		for _, legacy := range accountsettings.LegacyFields {
			if name == legacy {
				return ErrLegacyAccountSettings
			}
		}
	}
	return nil
}

func redisString(value any) string {
	text, _ := value.(string)
	return text
}

func decodeField(value any, output any) bool {
	return value == nil || json.Unmarshal([]byte(redisString(value)), output) == nil
}

func (s *RedisStore) watch(ctx context.Context, keys []string, change func(*redis.Tx) error) error {
	for attempt := 0; attempt < 16; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := s.client.Watch(ctx, change, keys...)
		if !errors.Is(err, redis.TxFailedErr) {
			return err
		}
	}
	return fmt.Errorf("Redis account changed too often: %w", redis.TxFailedErr)
}
