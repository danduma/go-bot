package controller

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/redis/go-redis/v9"
)

const (
	passwordField   = "passwordHash"
	sessionPrefix   = "session:"
	appAccessPrefix = "app-access:"
	signInPrefix    = "sign-ins:"
)

func (s *RedisStore) SetPassword(ctx context.Context, id, hash string) error {
	key := accountPrefix + id
	return s.watch(ctx, []string{key}, func(tx *redis.Tx) error {
		if exists, err := tx.Exists(ctx, key).Result(); err != nil {
			return err
		} else if exists == 0 {
			return ErrAccountNotFound
		}
		_, err := tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.HSet(ctx, key, passwordField, hash)
			pipe.Del(ctx, signInPrefix+id)
			return nil
		})
		return err
	})
}

func (s *RedisStore) SaveSession(ctx context.Context, key string, session Session) error {
	data, err := json.Marshal(session)
	if err != nil {
		return err
	}
	// People sign in once per device, so sessions have no expiry. Signing out or
	// setting a new password ends them.
	return s.client.MSet(ctx, sessionPrefix+key, data, appAccessPrefix+session.AppAccess, key).Err()
}

func (s *RedisStore) Session(ctx context.Context, key string) (Session, error) {
	data, err := s.client.Get(ctx, sessionPrefix+key).Bytes()
	if errors.Is(err, redis.Nil) {
		return Session{}, ErrSessionNotFound
	}
	if err != nil {
		return Session{}, err
	}
	var session Session
	return session, json.Unmarshal(data, &session)
}

func (s *RedisStore) AppSession(ctx context.Context, access string) (Session, error) {
	key, err := s.client.Get(ctx, appAccessPrefix+access).Result()
	if errors.Is(err, redis.Nil) {
		return Session{}, ErrSessionNotFound
	}
	if err != nil {
		return Session{}, err
	}
	return s.Session(ctx, key)
}

func (s *RedisStore) DeleteSession(ctx context.Context, key string) error {
	session, err := s.Session(ctx, key)
	if errors.Is(err, ErrSessionNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.client.Del(ctx, sessionPrefix+key, appAccessPrefix+session.AppAccess).Err()
}

func (s *RedisStore) CountSignIn(ctx context.Context, id string) (int64, error) {
	var count *redis.IntCmd
	_, err := s.client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		count = pipe.Incr(ctx, signInPrefix+id)
		pipe.ExpireNX(ctx, signInPrefix+id, failedSignInWindow)
		return nil
	})
	return count.Val(), err
}

func (s *RedisStore) ClearSignIns(ctx context.Context, id string) error {
	return s.client.Del(ctx, signInPrefix+id).Err()
}
