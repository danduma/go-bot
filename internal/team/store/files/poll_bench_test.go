package files

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go-bot/internal/team/domain"
)

func pollFixture(b *testing.B, messages int) (*Store, string) {
	b.Helper()
	store, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { store.Close() })
	state := domain.NewState(domain.Team{ID: uuid.NewString(), Name: "Team", CreatedAt: time.Now().UTC()})
	state.Conversations["group"] = domain.Conversation{ID: "group", Kind: "group"}
	text := strings.Repeat("message text ", 40)
	for i := range messages {
		id := fmt.Sprint(i)
		state.Messages["group"] = append(state.Messages["group"], domain.Message{ID: id, Seq: domain.Sequence(i + 1), Content: []domain.Block{{Type: "text", Text: text}}})
		state.Runs[id] = domain.Run{ID: id, Status: "completed", ConversationID: "group"}
	}
	state.Runs["0"] = domain.Run{ID: "0", Status: "running", ConversationID: "group"}
	if err := store.Create(state); err != nil {
		b.Fatal(err)
	}
	return store, state.Team.ID
}

func BenchmarkPollRun(b *testing.B) {
	for _, messages := range []int{100, 2000} {
		store, id := pollFixture(b, messages)
		b.Run(fmt.Sprintf("Read/%d", messages), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if state, _, err := store.Read(id); err != nil || state.Runs["0"].Status != "running" {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("Snapshot/%d", messages), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if state, _, err := store.Snapshot(id); err != nil || state.Runs["0"].Status != "running" {
					b.Fatal(err)
				}
			}
		})
	}
}
