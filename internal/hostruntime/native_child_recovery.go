package hostruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"

	"kami/harness/assembly"
	"kami/harness/failure"
	"kami/harness/session"
)

// reportStoppedChildren tells a resumed parent about background children that
// were working when its previous runtime ended. Their processes are gone, so
// no settlement can arrive; send_message continues them from their journals.
func reportStoppedChildren(ctx context.Context, parent *assembly.NativeLive) {
	events, err := parent.Session.DurableEventsFrom(int(parent.Session.InheritedEventCount()))
	if err != nil {
		log.Printf("could not read child history of Session %s: %v", parent.Session.Header().ID, err)
		failure.Report(ctx, err, "looking for stopped subagents of chat %s", parent.Session.Header().ID)
		return
	}
	for _, id := range unreportedChildren(events) {
		summary := fmt.Sprintf("Background subagent %s stopped before it reported a result.", id)
		message, err := nativeAgentMessage(map[string]any{
			"kind": "subagent-settled", "form": "notice", "summary": summary, "senderSessionId": id,
		}, summary+"\nIts work was interrupted when this session closed. Use send_message to continue it.")
		if err == nil {
			_, err = parent.Agent.SteerMessage(ctx, message)
		}
		if err != nil {
			log.Printf("could not report stopped child %s: %v", id, err)
			failure.Report(ctx, err, "telling of stopped subagent %s", id)
			return
		}
	}
}

// unreportedChildren reads only the parent's own journal. A child owes a
// report from its spawn or a later send_message until its settlement arrives
// or the parent interrupts it. Workflow children report to their script.
func unreportedChildren(events []sessionformat.Event) []string {
	owed := map[string]bool{}
	order := []string{}
	for _, event := range events {
		switch event.Type {
		case "subagent/catalog":
			entry, err := sessionformat.DecodeSubagentCatalog(event.Data)
			if err == nil && entry.Mode == "continuable" {
				order = append(order, entry.ChildID)
				owed[entry.ChildID] = true
			}
		case "tool-workflow/agent-start":
			var start struct {
				ChildID string `json:"childId"`
			}
			if json.Unmarshal(event.Data, &start) == nil {
				owed[start.ChildID] = false
			}
		case "assistant/message":
			if !bytes.Contains(event.Data, []byte("send_message")) && !bytes.Contains(event.Data, []byte("interrupt_agent")) {
				continue
			}
			var assistant struct {
				Message struct {
					Content []struct{ Type, Name, Arguments string }
				}
			}
			if json.Unmarshal(event.Data, &assistant) != nil {
				continue
			}
			for _, call := range assistant.Message.Content {
				if call.Type != "tool-call" || call.Name != "send_message" && call.Name != "interrupt_agent" {
					continue
				}
				var target struct {
					AgentID string `json:"agent_id"`
				}
				if json.Unmarshal([]byte(call.Arguments), &target) == nil {
					owed[target.AgentID] = call.Name == "send_message"
				}
			}
		case "agent/inbox/spliced":
			if !bytes.Contains(event.Data, []byte("subagent-settled")) {
				continue
			}
			var splice struct {
				Inserted []struct {
					Source struct {
						Kind   string `json:"kind"`
						Sender string `json:"senderSessionId"`
					} `json:"source"`
				} `json:"inserted"`
			}
			if json.Unmarshal(event.Data, &splice) != nil {
				continue
			}
			for _, message := range splice.Inserted {
				if message.Source.Kind == "subagent-settled" {
					owed[message.Source.Sender] = false
				}
			}
		}
	}
	unreported := []string{}
	for _, id := range order {
		if owed[id] {
			unreported = append(unreported, id)
		}
	}
	return unreported
}
