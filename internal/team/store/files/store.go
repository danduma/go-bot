// Package files persists each Team in a separately locked append-only journal.
package files

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"go-bot/internal/durablefs"
	"go-bot/internal/localstate"
	"go-bot/internal/team/domain"
	"golang.org/x/sys/unix"
)

var ErrNotFound = errors.New("team not found")
var ErrClosed = errors.New("team store closed")

const segmentBytes = 32 << 20
const maxRecordBytes = 32 << 20

type operation struct {
	Type string          `json:"type"`
	ID   string          `json:"id,omitempty"`
	Data json.RawMessage `json:"data"`
}
type transaction struct {
	Version int             `json:"version"`
	Seq     domain.Sequence `json:"txSeq"`
	ID      string          `json:"txId"`
	At      time.Time       `json:"at"`
	Ops     []operation     `json:"ops"`
}
type envelope struct {
	Payload json.RawMessage `json:"payload"`
	SHA256  string          `json:"sha256"`
}
type Commit struct {
	Seq domain.Sequence `json:"txSeq"`
	At  time.Time       `json:"at"`
}
type entry struct {
	mu      sync.Mutex
	dir     string
	state   domain.State
	seq     domain.Sequence
	segment int
	file    *os.File
	lock    *os.File
	poison  error
	closed  bool
	deleted bool
}
type Store struct {
	mu      sync.Mutex
	root    string
	entries map[string]*entry
	closed  bool
}

func Open(root string) (*Store, error) {
	if err := durablefs.EnsureDirectory(root); err != nil {
		return nil, err
	}
	if err := privateDir(root); err != nil {
		return nil, err
	}
	return &Store{root: root, entries: map[string]*entry{}}, nil
}
func privateDir(path string) error {
	i, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !i.IsDir() || i.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("unsafe Team directory %s", path)
	}
	return os.Chmod(path, 0700)
}
func validID(id string) bool  { return uuid.Validate(id) == nil && !strings.ContainsAny(id, "/\\") }
func (s *Store) Root() string { return s.root }
func (s *Store) get(id string) (*entry, error) {
	if !validID(id) {
		return nil, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	if e := s.entries[id]; e != nil {
		return e, nil
	}
	dir := filepath.Join(s.root, id)
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	e, err := openEntry(dir, id)
	if err == nil {
		s.entries[id] = e
	}
	return e, err
}
func (s *Store) Create(state domain.State) error {
	if !validID(state.Team.ID) {
		return errors.New("invalid Team ID")
	}
	if err := state.Validate(); err != nil {
		return err
	}
	for _, messages := range state.Messages {
		if err := validateAppend(0, messages); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	dest := filepath.Join(s.root, state.Team.ID)
	if _, err := os.Lstat(dest); err == nil {
		return errors.New("Team already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	staging, err := os.MkdirTemp(s.root, ".create-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err = durablefs.EnsureDirectory(filepath.Join(staging, "journal")); err != nil {
		return err
	}
	for _, name := range []string{"indexes"} {
		if err = durablefs.EnsureDirectory(filepath.Join(staging, name)); err != nil {
			return err
		}
	}
	manifest := struct {
		ID        string    `json:"id"`
		Version   int       `json:"version"`
		CreatedAt time.Time `json:"createdAt"`
	}{state.Team.ID, 1, state.Team.CreatedAt}
	data, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	if err = localstate.WritePrivate(filepath.Join(staging, "manifest.json"), data); err != nil {
		return err
	}
	initial, err := json.Marshal(state)
	if err != nil {
		return err
	}
	tx := transaction{Version: 1, Seq: 1, ID: uuid.NewString(), At: time.Now().UTC(), Ops: []operation{{Type: "state.created", Data: initial}}}
	line, err := encode(tx)
	if err != nil {
		return err
	}
	if err = localstate.WritePrivate(filepath.Join(staging, "journal", "0000000000000001.jsonl"), line); err != nil {
		return err
	}
	if err = os.Rename(staging, dest); err != nil {
		return err
	}
	return syncDir(s.root)
}
func (s *Store) Read(id string) (domain.State, domain.Sequence, error) {
	state, seq, err := s.Snapshot(id)
	if err != nil {
		return domain.State{}, 0, err
	}
	copy, err := state.Clone()
	return copy, seq, err
}

// Snapshot returns the committed state without copying it, for frequent polls.
// Every commit installs a new state and leaves this one as it is, so callers
// may keep it but must not change anything it refers to.
func (s *Store) Snapshot(id string) (domain.State, domain.Sequence, error) {
	e, err := s.get(id)
	if err != nil {
		return domain.State{}, 0, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.deleted {
		return domain.State{}, 0, ErrNotFound
	}
	if e.closed {
		return domain.State{}, 0, ErrClosed
	}
	if err = e.recover(id); err != nil {
		return domain.State{}, 0, err
	}
	return e.state, e.seq, nil
}

// Update commits only changed entities and newly appended public messages.
// The callback receives a detached snapshot and must not perform engine calls.
// TeamService appends public messages; this internal API does not edit old rows.
func (s *Store) Update(id string, change func(*domain.State) error) (Commit, error) {
	e, err := s.get(id)
	if err != nil {
		return Commit{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.deleted {
		return Commit{}, ErrNotFound
	}
	if e.closed {
		return Commit{}, ErrClosed
	}
	if err = e.recover(id); err != nil {
		return Commit{}, err
	}
	next, err := e.state.Clone()
	if err != nil {
		return Commit{}, err
	}
	if err = change(&next); err != nil {
		return Commit{}, err
	}
	if next.Team.ID != id {
		return Commit{}, errors.New("cannot change Team ID")
	}
	if err = next.Validate(); err != nil {
		return Commit{}, err
	}
	ops, err := diff(e.state, next)
	if err != nil {
		return Commit{}, err
	}
	if len(ops) == 0 {
		return Commit{Seq: e.seq}, nil
	}
	tx := transaction{Version: 1, Seq: e.seq + 1, ID: uuid.NewString(), At: time.Now().UTC(), Ops: ops}
	line, err := encode(tx)
	if err != nil {
		return Commit{}, err
	}
	info, err := e.file.Stat()
	if err != nil {
		e.poison = err
		return Commit{}, err
	}
	if info.Size() > 0 && info.Size()+int64(len(line)) > segmentBytes {
		if err = e.rotate(); err != nil {
			e.poison = err
			return Commit{}, err
		}
	}
	if _, err = e.file.Write(line); err == nil {
		err = e.file.Sync()
	}
	if err != nil {
		e.poison = fmt.Errorf("Team write outcome uncertain: %w", err)
		return Commit{}, e.poison
	}
	// Persisted public rows are not a writable part of the callback. Keep that
	// prefix directly; only the newly appended tail belongs to this change.
	for cid, previous := range e.state.Messages {
		rows, ok := next.Messages[cid]
		if !ok {
			next.Messages[cid] = previous
			continue
		}
		copy(rows[:len(previous)], previous)
	}
	e.state = next
	e.seq = tx.Seq
	return Commit{Seq: tx.Seq, At: tx.At}, nil
}
func (s *Store) List() ([]domain.Team, error) {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return nil, ErrClosed
	}
	names, err := os.ReadDir(s.root)
	if err != nil {
		return nil, err
	}
	out := []domain.Team{}
	for _, name := range names {
		if !validID(name.Name()) {
			continue
		}
		state, _, err := s.Read(name.Name())
		if err != nil {
			// A damaged Team must not prevent other Teams or personal Host
			// features from starting. Its actual read/write still fails closed.
			out = append(out, domain.Team{ID: name.Name(), Name: "Unavailable team", Unavailable: true})
			continue
		}
		out = append(out, state.Team)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	var errs []error
	for _, e := range s.entries {
		e.mu.Lock()
		e.closed = true
		if e.poison == nil {
			errs = append(errs, e.file.Close())
		} else {
			_ = e.file.Close() // A failed recovery may have closed it already.
		}
		errs = append(errs, e.lock.Close())
		e.mu.Unlock()
	}
	return errors.Join(errs...)
}
func encode(tx transaction) ([]byte, error) {
	payload, err := json.Marshal(tx)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	b, err := json.Marshal(envelope{payload, hex.EncodeToString(sum[:])})
	if err != nil {
		return nil, err
	}
	if len(b)+1 > maxRecordBytes {
		return nil, errors.New("Team transaction is too large")
	}
	return append(b, '\n'), nil
}
func openEntry(dir, id string) (_ *entry, err error) {
	if err = privateDir(dir); err != nil {
		return nil, err
	}
	for _, name := range []string{"journal", "indexes"} {
		if err = privateDir(filepath.Join(dir, name)); err != nil {
			return nil, err
		}
	}
	lock, err := os.OpenFile(filepath.Join(dir, "team.lock"), os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("Team already has a writer: %w", err)
	}
	e, err := replayEntry(dir, id)
	if err != nil {
		lock.Close()
		return nil, err
	}
	e.lock = lock
	return e, nil
}

// recover settles a failed write before anything else uses this Team. Only the
// journal knows whether that write was committed, so it is replayed under the
// lock this entry still holds. A failed replay is tried again on next access.
func (e *entry) recover(id string) error {
	if e.poison == nil {
		return nil
	}
	_ = e.file.Close()
	fresh, err := replayEntry(e.dir, id)
	if err != nil {
		return errors.Join(e.poison, err)
	}
	// The replay can include a record whose own fsync failed.
	if err = errors.Join(fresh.file.Sync(), syncDir(filepath.Join(e.dir, "journal"))); err != nil {
		_ = fresh.file.Close()
		return errors.Join(e.poison, err)
	}
	e.state, e.seq, e.segment, e.file, e.poison = fresh.state, fresh.seq, fresh.segment, fresh.file, nil
	return nil
}

// replayEntry reads one Team journal. The caller holds the Team lock.
func replayEntry(dir, id string) (_ *entry, err error) {
	e := &entry{dir: dir}
	defer func() {
		if err != nil && e.file != nil {
			e.file.Close()
		}
	}()
	manifest, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, err
	}
	var identity struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	}
	if json.Unmarshal(manifest, &identity) != nil || identity.ID != id || identity.Version != 1 {
		return nil, errors.New("invalid Team manifest")
	}
	segments, err := os.ReadDir(filepath.Join(dir, "journal"))
	if err != nil {
		return nil, err
	}
	if len(segments) == 0 {
		return nil, errors.New("missing Team journal")
	}
	for i, name := range segments {
		expected := fmt.Sprintf("%016d.jsonl", i+1)
		if name.Name() != expected {
			return nil, errors.New("invalid Team journal segment order")
		}
		f, openErr := os.OpenFile(filepath.Join(dir, "journal", expected), os.O_RDWR|unix.O_NOFOLLOW, 0600)
		if openErr != nil {
			return nil, openErr
		}
		if info, statErr := f.Stat(); statErr != nil || !info.Mode().IsRegular() || info.Size() > segmentBytes {
			f.Close()
			return nil, errors.New("invalid Team journal segment size or type")
		}
		readErr := e.replay(f, i == len(segments)-1)
		if readErr != nil {
			f.Close()
			return nil, fmt.Errorf("invalid Team journal %s: %w", expected, readErr)
		}
		if i == len(segments)-1 {
			e.file = f
			e.segment = i + 1
			if _, err = f.Seek(0, io.SeekEnd); err != nil {
				return nil, err
			}
		} else {
			f.Close()
		}
	}
	if e.state.Team.ID != id {
		return nil, errors.New("Team journal identity mismatch")
	}
	return e, e.state.Validate()
}
func (e *entry) replay(f *os.File, last bool) error {
	r := bufio.NewReader(f)
	var offset int64
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > maxRecordBytes {
			return errors.New("oversize Team record")
		}
		if errors.Is(err, io.EOF) {
			if len(line) > 0 {
				if !last {
					return errors.New("incomplete non-final segment")
				}
				if err = f.Truncate(offset); err != nil {
					return err
				}
				return f.Sync()
			}
			return nil
		}
		if err != nil {
			return err
		}
		var env envelope
		if err = json.Unmarshal(line, &env); err != nil {
			return err
		}
		sum := sha256.Sum256(env.Payload)
		if hex.EncodeToString(sum[:]) != env.SHA256 {
			return errors.New("Team checksum mismatch")
		}
		var tx transaction
		if err = json.Unmarshal(env.Payload, &tx); err != nil {
			return err
		}
		if tx.Version != 1 || tx.Seq != e.seq+1 {
			return errors.New("invalid Team transaction sequence")
		}
		for _, op := range tx.Ops {
			if err = apply(&e.state, op, e.seq == 0); err != nil {
				return err
			}
		}
		e.seq = tx.Seq
		offset += int64(len(line))
	}
}
func (e *entry) rotate() error {
	name := fmt.Sprintf("%016d.jsonl", e.segment+1)
	f, err := os.OpenFile(filepath.Join(e.dir, "journal", name), os.O_CREATE|os.O_EXCL|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	if err = f.Sync(); err == nil {
		err = syncDir(filepath.Join(e.dir, "journal"))
	}
	if err != nil {
		f.Close()
		return err
	}
	if err = e.file.Close(); err != nil {
		f.Close()
		return err
	}
	e.file = f
	e.segment++
	return nil
}
func syncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}
func put[T any](ops *[]operation, kind, id string, value T) error {
	b, err := json.Marshal(value)
	if err == nil {
		*ops = append(*ops, operation{kind, id, b})
	}
	return err
}

// Compare the journal representation. Optional empty slices round-trip as nil;
// that is the same durable metadata value and does not require another write.
func equalDurable[T any](a, b T) bool {
	left, err := json.Marshal(a)
	if err != nil {
		return false
	}
	right, err := json.Marshal(b)
	return err == nil && bytes.Equal(left, right)
}

func mapDiff[T any](ops *[]operation, kind string, old, next map[string]T) error {
	keys := make([]string, 0, len(next))
	for id := range next {
		keys = append(keys, id)
	}
	sort.Strings(keys)
	for id := range old {
		if _, ok := next[id]; !ok {
			return errors.New("Team entities must be archived, not silently removed")
		}
	}
	for _, id := range keys {
		if !equalDurable(old[id], next[id]) {
			if err := put(ops, kind, id, next[id]); err != nil {
				return err
			}
		}
	}
	return nil
}

// Existing public rows are owned by TeamService's append-only message API.
// Validate only the new tail, without rechecking historical message content.
func validateAppend(previous int, messages []domain.Message) error {
	if len(messages) < previous {
		return errors.New("public message count cannot shrink")
	}
	for i := previous; i < len(messages); i++ {
		if messages[i].Seq != domain.Sequence(i+1) || messages[i].ID == "" {
			return errors.New("invalid appended message order")
		}
	}
	return nil
}

func diff(old, next domain.State) ([]operation, error) {
	ops := []operation{}
	if !equalDurable(old.Team, next.Team) {
		if err := put(&ops, "team.put", "", next.Team); err != nil {
			return nil, err
		}
	}
	for _, err := range []error{mapDiff(&ops, "bot.put", old.Bots, next.Bots), mapDiff(&ops, "conversation.put", old.Conversations, next.Conversations), mapDiff(&ops, "binding.put", old.Bindings, next.Bindings), mapDiff(&ops, "run.put", old.Runs, next.Runs), mapDiff(&ops, "mail.put", old.Mail, next.Mail), mapDiff(&ops, "question.put", old.Questions, next.Questions)} {
		if err != nil {
			return nil, err
		}
	}
	keys := make([]string, 0, len(next.Messages))
	for id := range next.Messages {
		keys = append(keys, id)
	}
	sort.Strings(keys)
	for _, id := range keys {
		before, after := old.Messages[id], next.Messages[id]
		if err := validateAppend(len(before), after); err != nil {
			return nil, err
		}
		for _, m := range after[len(before):] {
			if err := put(&ops, "message.append", id, m); err != nil {
				return nil, err
			}
		}
	}
	return ops, nil
}
func decodeInto[T any](raw json.RawMessage, out *T) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(out)
}
func apply(s *domain.State, op operation, initial bool) error {
	s.Normalize()
	switch op.Type {
	case "state.created":
		if !initial || s.Version != 0 {
			return errors.New("duplicate Team genesis")
		}
		err := decodeInto(op.Data, s)
		s.Normalize()
		if err != nil {
			return err
		}
		for _, messages := range s.Messages {
			if err := validateAppend(0, messages); err != nil {
				return err
			}
		}
		return nil
	case "team.put":
		return decodeInto(op.Data, &s.Team)
	case "bot.put":
		var v domain.Bot
		if err := decodeInto(op.Data, &v); err != nil {
			return err
		}
		s.Bots[op.ID] = v
	case "conversation.put":
		var v domain.Conversation
		if err := decodeInto(op.Data, &v); err != nil {
			return err
		}
		s.Conversations[op.ID] = v
	case "binding.put":
		var v domain.Binding
		if err := decodeInto(op.Data, &v); err != nil {
			return err
		}
		s.Bindings[op.ID] = v
	case "run.put":
		var v domain.Run
		if err := decodeInto(op.Data, &v); err != nil {
			return err
		}
		s.Runs[op.ID] = v
	case "mail.put":
		var v domain.Mail
		if err := decodeInto(op.Data, &v); err != nil {
			return err
		}
		s.Mail[op.ID] = v
	case "question.put":
		var v domain.Question
		if err := decodeInto(op.Data, &v); err != nil {
			return err
		}
		s.Questions[op.ID] = v
	case "message.append":
		var v domain.Message
		if err := decodeInto(op.Data, &v); err != nil {
			return err
		}
		if v.Seq != domain.Sequence(len(s.Messages[op.ID])+1) {
			return errors.New("non-contiguous public message")
		}
		s.Messages[op.ID] = append(s.Messages[op.ID], v)
	default:
		return errors.New("unknown Team operation")
	}
	return nil
}

// Delete withdraws the directory before closing its journal. Existing readers
// hold the same entry lock, so no stale writer can recreate the deleted Team.
func (s *Store) Delete(id string) error {
	e, err := s.get(id)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	tomb := filepath.Join(s.root, ".delete-"+id)
	if err = os.Rename(e.dir, tomb); err != nil {
		return err
	}
	e.closed = true
	e.deleted = true
	e.state = domain.State{}
	closeErr := errors.Join(e.file.Close(), e.lock.Close())
	// Keep the closed entry in memory: stale accesses fail instead of reopening.
	return errors.Join(closeErr, syncDir(s.root), os.RemoveAll(tomb))
}
