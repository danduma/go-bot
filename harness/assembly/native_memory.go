package assembly

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"kami/harness/agent"
	"kami/harness/clock"
	"kami/harness/memory"
	"kami/harness/session"
)

// fromTheHost are user messages in a journal that nobody has written.
var fromTheHost = []string{"runtime-context", "time-context", "repeat-tool-reminder", sessionformat.ChatContextSource}

// memorySource names the model, and the message that a note comes from: the last one
// that somebody has written in this conversation.
func (f NativeFactory) memorySource(s *sessionformat.LiveSession) func(context.Context) memory.Source {
	return func(ctx context.Context) memory.Source {
		model := f.ModelID
		if route, ok := agent.ModelRouteFromContext(ctx); ok {
			model = cmp.Or(route.Model, model)
		}
		id, place := s.Header().ID, ""
		if f.MemoryPlace != nil {
			place = f.MemoryPlace(id)
		}
		source := memory.Source{By: "kami/" + model, Resource: "kami-session:" + id,
			Title: cmp.Or(place, "Chat") + ", " + clock.Now().Format(time.DateOnly)}
		events := s.DurableEvents()
		for i := len(events) - 1; i >= 0; i-- {
			var message struct{ Source agent.MessageSource }
			if events[i].Type == "user/message" && json.Unmarshal(events[i].Data, &message) == nil && !slices.Contains(fromTheHost, message.Source.Kind) {
				source.Resource += fmt.Sprintf("#%d", events[i].Seq)
				break
			}
		}
		return source
	}
}
