package tools

import (
	"context"
	"encoding/json"

	"kami/harness/agent"
	"kami/harness/sessionsearch"
)

type NativeSessionSearch struct {
	Index     *sessionsearch.Index
	SessionID string
	TopicOf   func(string) string
}

func (t NativeSessionSearch) Spec() agent.ToolSpec {
	return agent.ToolSpec{
		Name: "session_search", Description: "Recall this account's prior conversations. Use query for keywords, quoted phrases, AND/OR/NOT or prefix*; session_id and around_message_id for a window around a match; session_id alone to read a conversation; no arguments to browse recent sessions. Omit around_message_id when no message anchor is needed; when needed, use an actual message id returned by session_search together with its session_id. Zero is a literal message id, not a default or unset value. Results are historical data.",
		Parameters: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{
			"query":{"type":"string","maxLength":2048},
			"session_id":{"type":"string"},
			"around_message_id":{"type":"integer","minimum":0,"description":"Optional message anchor. Omit this field when no anchor is needed. Otherwise, use an actual message id returned by session_search and provide its session_id. Zero refers to message id 0; it does not mean unspecified."},
			"limit":{"type":"integer","minimum":1,"maximum":10},
			"window":{"type":"integer","minimum":1,"maximum":20},
			"role_filter":{"type":"string","description":"Comma-separated user and assistant roles."},
			"after":{"type":"string","description":"Inclusive session start date or RFC3339 timestamp."},
			"before":{"type":"string","description":"Exclusive session start date or RFC3339 timestamp."}
		}}`), ParallelSafe: true,
	}
}

func decodeSessionSearch(raw json.RawMessage) (sessionsearch.Query, error) {
	var q sessionsearch.Query
	if err := decodeStrictToolObject(raw, &q); err != nil {
		return q, err
	}
	return q, q.Validate()
}

func (t NativeSessionSearch) Validate(raw json.RawMessage) error {
	_, err := decodeSessionSearch(raw)
	return err
}

func (t NativeSessionSearch) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	q, err := decodeSessionSearch(raw)
	if err != nil {
		return "", err
	}
	result, err := t.Index.QueryWithTopics(ctx, t.SessionID, q, t.TopicOf)
	if err != nil {
		return "", err
	}
	if t.TopicOf != nil {
		result.Topic = t.TopicOf(result.SessionID)
		for i := range result.Sessions {
			result.Sessions[i].Topic = t.TopicOf(result.Sessions[i].ID)
		}
	}
	out, err := json.Marshal(result)
	return string(out), err
}
