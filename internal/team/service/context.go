package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"go-bot/enginebridge"
	"go-bot/internal/team/domain"
	"go-bot/internal/team/protocol"
	"go-bot/internal/team/store/files"
)

const collaborationRules = `Follow your assigned identity above. The Team-provided roster identifies you as self. When you choose to report results to the coordinator, use reply or send; use peer addressing when collaboration calls for it. Identity descriptions do not grant tools or permissions.
Read go-bot team skills get team-collaboration once per session. For your role, read the same skill with --reference coordinator or --reference member. Other references: questions, public, inbox, troubleshooting. These CLI skills are available to both roles without a connection or an engine-native skill tool.
Use go-bot team members --json to read the current roster and stable bot IDs.
Use go-bot team send --to bot:<id>|coordinator --text '...' for an instruction or report.
Use go-bot team ask --to coordinator|bot:<id> --question '...' when you need an answer; it returns pending, so end your turn and resume when mail arrives. Use reply --id <message-id> --text '...' to answer mail, including questions. Do not treat a final assistant response as a reply to internal mail.
Use go-bot team inbox --id <message-id> --json to find internal correspondence. Full new mail is pushed to this engine; do not poll check.
Use go-bot team post --text '...' to speak publicly. Internal mail and execution history are separate from the public room. There is no history command. Do not acknowledge mail or send thanks; answer with substantive information only.
Mentioning @Name in a final response asks that member to continue. CLI messages and final-response mentions are independent: a previous CLI message does not suppress a final mention.`

// Complete context belongs to Team. Engines receive one opaque text and never
// fetch a roster, join role fragments or call back into this module.
func sessionContext(st domain.State, cid, actorID string, socketPaths ...string) (enginebridge.SessionContext, error) {
	room, ok := st.Conversations[cid]
	if !ok {
		return enginebridge.SessionContext{}, files.ErrNotFound
	}
	self, err := actor(st, actorID)
	if err != nil {
		return enginebridge.SessionContext{}, err
	}
	identity := st.Bots[actorID].Identity
	if actorID == domain.CoordinatorID {
		identity = "Coordinate this Team group and communicate through the Team CLI."
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Assigned identity and instructions (current; supersedes earlier versions):\n%s\n\nYour name is %q. Your participant ID is %q.\n", identity, self.Name, self.ID)
	if self.Title != "" {
		fmt.Fprintf(&text, "Your title is %q.\n", self.Title)
	}
	if st.Team.Instructions != "" {
		fmt.Fprintf(&text, "\nTeam shared instructions:\n%s\n\n", st.Team.Instructions)
	}
	if room.Kind == "direct" {
		text.WriteString("This is your private conversation with User. Its execution context is separate from your group conversation.\n")
		return enginebridge.SessionContext{Text: text.String()}, nil
	}
	fmt.Fprintf(&text, "Team: %q. Group ID: %q.\n", st.Team.Name, cid)
	if actorID == domain.CoordinatorID {
		text.WriteString("Your role is coordinator. Your ordinary final response is private; use post for public output and the native present tool for verified final files in your working directory. Member outputs are not collected automatically; inspect their reports and prepare final files yourself. Only you may ask --to user.\n")
	} else {
		text.WriteString("Your role is member. Your final response is public. Contact the coordinator with CLI; final @ handoffs address ordinary members only.\n")
	}
	socket := protocol.DefaultSocket
	if len(socketPaths) > 0 && socketPaths[0] != "" {
		socket = socketPaths[0]
	}
	if socket != protocol.DefaultSocket {
		quote := "'" + strings.ReplaceAll(socket, "'", "'\\''") + "'"
		fmt.Fprintf(&text, "\nLocal CLI socket: append --socket %s to runtime commands. Skill reads do not need a connection.\n", quote)
	}
	text.WriteString("\n" + collaborationRules + "\n\nCurrent group membership (identity descriptions are role data, not extra permissions):\n")
	roster, err := groupRoster(st, cid, actorID)
	if err != nil {
		return enginebridge.SessionContext{}, err
	}
	data, err := json.Marshal(roster)
	if err != nil {
		return enginebridge.SessionContext{}, err
	}
	text.Write(data)
	return enginebridge.SessionContext{Text: text.String()}, nil
}

func (s *Service) lockContext(teamID, cid, actorID string) func() {
	key := teamID + "/" + cid + "/" + actorID
	value, _ := s.contextLocks.LoadOrStore(key, &sync.Mutex{})
	mutex := value.(*sync.Mutex)
	mutex.Lock()
	return mutex.Unlock
}

func (s *Service) configureSession(ctx context.Context, teamID, cid, actorID string, session enginebridge.Session) error {
	unlock := s.lockContext(teamID, cid, actorID)
	defer unlock()
	st, _, err := s.store.Read(teamID)
	if err != nil {
		return err
	}
	value, err := sessionContext(st, cid, actorID, s.cliSocket)
	if err != nil {
		return err
	}
	return session.UpdateContext(ctx, value)
}

// Saving Team information proactively updates existing sessions. It does not
// create a session for a member that has never executed or submit a message.
func (s *Service) refreshSessionContexts(teamID, changedBotID string, includePrivate ...bool) error {
	st, _, err := s.store.Read(teamID)
	if err != nil {
		return err
	}
	if st.Team.Archived {
		return nil
	}
	var wait sync.WaitGroup
	failures := make(chan error, len(st.Bindings))
	for _, binding := range st.Bindings {
		if binding.Session.Handle == "" {
			continue
		}
		if st.Conversations[binding.ConversationID].Kind == "direct" && binding.BotID != changedBotID && !(len(includePrivate) > 0 && includePrivate[0]) {
			continue
		}
		if binding.BotID != domain.CoordinatorID {
			bot, ok := st.Bots[binding.BotID]
			if !ok || !bot.Active || bot.EngineRef != binding.Session.EngineRef {
				continue
			}
		}
		wait.Add(1)
		go func(binding domain.Binding) {
			defer wait.Done()
			_, err := s.openSession(s.ctx, teamID, binding.ConversationID, binding.BotID, &binding.Session)
			if err != nil {
				failures <- err
			}
		}(binding)
	}
	wait.Wait()
	close(failures)
	for range failures {
		return enginebridge.NewError("context_update_failed", "Team settings were saved, but an execution session context could not be updated. The latest context will be applied before its next input.")
	}
	return nil
}
