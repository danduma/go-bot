package host

import (
	"context"
	"go-bot/internal/engineadapters/nativehost"
	"go-bot/internal/hostruntime"
	"go-bot/internal/httpapi"
	"go-bot/internal/sessionmeta"
	teamservice "go-bot/internal/team/service"
	"os"
	"strings"
)

// Resolve only native private-chat references for the read-only UI. Group
// member executions never enter this view; coordinator facts have their own root.
func privatePresentationIDs(teams *teamservice.Service, teamID, cid string) ([]string, error) {
	st, _, err := teams.Read(teamID)
	if err != nil {
		return nil, err
	}
	room, ok := st.Conversations[cid]
	if !ok || room.Kind != "direct" {
		return nil, os.ErrNotExist
	}
	ids := []string{}
	seen := map[string]bool{}
	for _, run := range st.Runs {
		if run.ConversationID != cid || run.BotID != room.BotID || run.Ref == nil || run.Ref.Session.EngineRef != "native-default" {
			continue
		}
		sid, err := nativehost.NativeSessionID(run.Ref.Session)
		if err != nil {
			return nil, err
		}
		if !seen[sid] {
			seen[sid] = true
			ids = append(ids, sid)
		}
	}
	return ids, nil
}
func conversationPresentations(ctx context.Context, teams *teamservice.Service, coordinators *coordinatorHosts, native *hostruntime.NativeHost, teamID, cid string) ([]httpapi.PresentationSession, error) {
	st, _, err := teams.Read(teamID)
	if err != nil {
		return nil, err
	}
	if st.Conversations[cid].Kind == "group" {
		return coordinators.PresentationSessions(ctx, teamID)
	}
	ids, err := privatePresentationIDs(teams, teamID, cid)
	if err != nil {
		return nil, err
	}
	result := []httpapi.PresentationSession{}
	for _, sid := range ids {
		artifact, err := native.SessionArtifact(ctx, sid)
		if err != nil {
			return nil, err
		}
		result = append(result, httpapi.PresentationSession{SessionID: sid, Events: artifact.Events})
	}
	return result, nil
}
func privatePresentationWorkspace(ctx context.Context, teams *teamservice.Service, native *hostruntime.NativeHost, teamID, cid, sid string) (string, error) {
	ids, err := privatePresentationIDs(teams, teamID, cid)
	if err != nil {
		return "", err
	}
	for _, id := range ids {
		if id == sid {
			if _, err := native.SessionArtifact(ctx, sid); err != nil {
				return "", err
			}
			workspace := native.WorkspaceForSession(sid)
			if workspace != "" {
				return workspace, nil
			}
		}
	}
	return "", os.ErrNotExist
}
func nativePresentationSources(root string, native *hostruntime.NativeHost, coordinators *coordinatorHosts) map[string]httpapi.NativePresentationRuntime {
	result := coordinators.StreamPresentationSessions()
	sessions, _ := native.StreamSessions()
	for id, runtime := range sessions {
		meta, err := sessionmeta.Read(root, id)
		if err == nil && strings.HasPrefix(meta.OwnerScope, "team-direct:") {
			result[id] = httpapi.NativePresentationRuntime{Runtime: runtime}
		}
	}
	return result
}
