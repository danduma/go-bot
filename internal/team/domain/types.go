// Package domain contains the product data owned by Team, never engine history.
package domain

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"go-bot/enginebridge"
)

// CoordinatorID is an application actor, never a member or an engine kind.
const CoordinatorID = "coordinator"

type Mail struct {
	ID                    string    `json:"id"`
	Seq                   Sequence  `json:"seq"`
	ConversationID        string    `json:"conversationId"`
	From                  Sender    `json:"from"`
	To                    string    `json:"to"`
	Kind                  string    `json:"kind"`
	Text                  string    `json:"text"`
	ReplyTo               string    `json:"replyTo,omitempty"`
	RootPublicMessageID   string    `json:"rootPublicMessageId,omitempty"`
	CreatedAt             time.Time `json:"createdAt"`
	RunID                 string    `json:"runId,omitempty"`
	Delivery              string    `json:"delivery"`
	SourcePublicMessageID string    `json:"sourcePublicMessageId,omitempty"`
	QuestionState         string    `json:"questionState,omitempty"`
}

type Question struct {
	PublicMessageID string    `json:"publicMessageId,omitempty"`
	ID              string    `json:"id"`
	ConversationID  string    `json:"conversationId"`
	Asker           string    `json:"asker"`
	Recipient       string    `json:"recipient"`
	Text            string    `json:"text"`
	Options         []string  `json:"options,omitempty"`
	State           string    `json:"state"`
	Answer          string    `json:"answer,omitempty"`
	AnswerMessageID string    `json:"answerMessageId,omitempty"`
	Reason          string    `json:"reason,omitempty"`
	Epoch           Sequence  `json:"epoch"`
	CreatedAt       time.Time `json:"createdAt"`
}

// Sequence is encoded as a string so browser clients cannot lose precision.
type Sequence uint64

func (n Sequence) MarshalJSON() ([]byte, error) {
	return json.Marshal(strconv.FormatUint(uint64(n), 10))
}
func (n *Sequence) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err == nil {
		*n = Sequence(v)
	}
	return err
}

type Team struct {
	Instructions       string    `json:"instructions"`
	OriginDefinitionID string    `json:"originDefinitionId,omitempty"`
	Deleting           bool      `json:"deleting,omitempty"`
	DeletingWorkspace  bool      `json:"deletingWorkspace,omitempty"`
	ID                 string    `json:"id"`
	Name               string    `json:"name"`
	CreatedAt          time.Time `json:"createdAt"`
	Archived           bool      `json:"archived"`
	NextRun            Sequence  `json:"nextRun"`
	NextMail           Sequence  `json:"nextMail,omitempty"`
	Unavailable        bool      `json:"unavailable,omitempty"`
}
type Bot struct {
	Title              string   `json:"title"`
	AvatarID           string   `json:"avatarId,omitempty"`
	OriginDefinitionID string   `json:"originDefinitionId,omitempty"`
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	Identity           string   `json:"identity"`
	EngineRef          string   `json:"engineRef"`
	Revision           Sequence `json:"revision"`
	Active             bool     `json:"active"`
}
type Conversation struct {
	ID     string   `json:"id"`
	Kind   string   `json:"kind"`
	BotID  string   `json:"botId,omitempty"`
	BotIDs []string `json:"botIds,omitempty"`
}
type Block struct {
	Type     string                    `json:"type"`
	Text     string                    `json:"text,omitempty"`
	Resource *enginebridge.ResourceRef `json:"resource,omitempty"`
}
type Sender struct {
	Title    string   `json:"title,omitempty"`
	Revision Sequence `json:"revision,omitempty"`
	Kind     string   `json:"kind"`
	ID       string   `json:"id"`
	Name     string   `json:"name"`
}
type Origin struct {
	BindingID string              `json:"bindingId"`
	Epoch     Sequence            `json:"epoch"`
	RunID     string              `json:"runId"`
	Ref       enginebridge.RunRef `json:"ref"`
	OutputID  string              `json:"outputId"`
}
type Message struct {
	ID      string    `json:"id"`
	Seq     Sequence  `json:"seq"`
	At      time.Time `json:"at"`
	Sender  Sender    `json:"sender"`
	Content []Block   `json:"content"`
	Targets []string  `json:"targets"`
	ReplyTo []string  `json:"replyTo,omitempty"`
	Origin  *Origin   `json:"origin,omitempty"`
}
type Range struct {
	From Sequence `json:"from"`
	To   Sequence `json:"to"`
}
type Binding struct {
	ID             string                  `json:"id"`
	BotID          string                  `json:"botId"`
	ConversationID string                  `json:"conversationId"`
	Epoch          Sequence                `json:"epoch"`
	Session        enginebridge.SessionRef `json:"session"`
	HistoryStart   Sequence                `json:"historyStart"`
	CoveredThrough Sequence                `json:"coveredThrough"`
	CoveredRanges  []Range                 `json:"coveredRanges"`
}

func (b Binding) Covers(seq Sequence) bool {
	if seq < b.HistoryStart || seq <= b.CoveredThrough {
		return true
	}
	for _, r := range b.CoveredRanges {
		if seq >= r.From && seq <= r.To {
			return true
		}
	}
	return false
}
func (b *Binding) Cover(seqs ...Sequence) {
	if b.HistoryStart > 0 && b.CoveredThrough < b.HistoryStart-1 {
		b.CoveredThrough = b.HistoryStart - 1
	}
	for _, seq := range seqs {
		if b.Covers(seq) {
			continue
		}
		b.CoveredRanges = append(b.CoveredRanges, Range{seq, seq})
	}
	// The sparse set is normally tiny: own replies following concurrent input.
	for i := 1; i < len(b.CoveredRanges); i++ {
		for j := i; j > 0 && b.CoveredRanges[j].From < b.CoveredRanges[j-1].From; j-- {
			b.CoveredRanges[j], b.CoveredRanges[j-1] = b.CoveredRanges[j-1], b.CoveredRanges[j]
		}
	}
	merged := make([]Range, 0, len(b.CoveredRanges))
	for _, r := range b.CoveredRanges {
		if len(merged) > 0 && r.From <= merged[len(merged)-1].To+1 {
			if r.To > merged[len(merged)-1].To {
				merged[len(merged)-1].To = r.To
			}
		} else {
			merged = append(merged, r)
		}
	}
	b.CoveredRanges = nil
	for _, r := range merged {
		if r.From <= b.CoveredThrough+1 {
			if r.To > b.CoveredThrough {
				b.CoveredThrough = r.To
			}
		} else {
			b.CoveredRanges = append(b.CoveredRanges, r)
		}
	}
}

type Delivery struct {
	HighWater   Sequence   `json:"highWater"`
	MessageIDs  []string   `json:"messageIds"`
	MessageSeqs []Sequence `json:"messageSeqs"`
	Applied     bool       `json:"applied"`
}
type Run struct {
	OutputID        string                    `json:"outputId,omitempty"`
	ID              string                    `json:"id"`
	Order           Sequence                  `json:"order"`
	BotID           string                    `json:"botId"`
	ConversationID  string                    `json:"conversationId"`
	BindingID       string                    `json:"bindingId,omitempty"`
	Epoch           Sequence                  `json:"epoch"`
	Triggers        []string                  `json:"triggers"`
	MailIDs         []string                  `json:"mailIds,omitempty"`
	Ingress         *enginebridge.DeliveryRef `json:"ingress,omitempty"`
	Status          string                    `json:"status"`
	Error           string                    `json:"error,omitempty"`
	Failure         *enginebridge.Error       `json:"failure,omitempty"`
	FailureStage    string                    `json:"failureStage,omitempty"`
	CreatedAt       time.Time                 `json:"createdAt"`
	Ref             *enginebridge.RunRef      `json:"ref,omitempty"`
	Delivery        *Delivery                 `json:"delivery,omitempty"`
	SupersededBy    string                    `json:"supersededBy,omitempty"`
	CancelRequested bool                      `json:"cancelRequested,omitempty"`
	NotifiedFailure string                    `json:"notifiedFailure,omitempty"`
}

func (r Run) Terminal() bool {
	return r.Status == "completed" || r.Status == "failed" || r.Status == "cancelled" || r.SupersededBy != ""
}

// Unknown attempts may be explicitly abandoned. Local queued inputs have not
// reached an engine and can be replanned; already admitted inputs must stop first.
func (r Run) BlocksContextReset() bool {
	return !r.Terminal() && r.Status != "unknown" && !(r.Status == "queued" && r.Ref == nil && r.Ingress == nil)
}

type State struct {
	Version       int                     `json:"version"`
	Team          Team                    `json:"team"`
	Bots          map[string]Bot          `json:"bots"`
	Conversations map[string]Conversation `json:"conversations"`
	Messages      map[string][]Message    `json:"messages"`
	Bindings      map[string]Binding      `json:"bindings"`
	Runs          map[string]Run          `json:"runs"`
	Mail          map[string]Mail         `json:"mail"`
	Questions     map[string]Question     `json:"questions"`
}

// Normalize initializes the communication collections used by journal operations.
func (s *State) Normalize() {
	if s.Mail == nil {
		s.Mail = map[string]Mail{}
	}
	if s.Questions == nil {
		s.Questions = map[string]Question{}
	}
}

func NewState(t Team) State {
	return State{Version: 1, Team: t, Bots: map[string]Bot{}, Conversations: map[string]Conversation{}, Messages: map[string][]Message{}, Bindings: map[string]Binding{}, Runs: map[string]Run{}, Mail: map[string]Mail{}, Questions: map[string]Question{}}
}
func (s State) Clone() (State, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return State{}, err
	}
	var out State
	err = json.Unmarshal(b, &out)
	out.Normalize()
	return out, err
}
func (s State) Validate() error {
	if s.Version != 1 || s.Team.ID == "" {
		return fmt.Errorf("invalid Team state")
	}
	for id, c := range s.Conversations {
		if id != c.ID || (c.Kind != "direct" && c.Kind != "group") {
			return fmt.Errorf("invalid conversation")
		}
	}
	return nil
}
