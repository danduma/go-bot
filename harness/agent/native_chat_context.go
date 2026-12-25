package agent

import (
	"encoding/json"

	"github.com/google/uuid"
)

// ensureChatContext tells the model about reactions and quotes it has not heard
// of. Storing the note marks them as told, so most steps add nothing.
func (a *NativeLoop) ensureChatContext() error {
	message, err := a.session.ChatContextMessage(uuid.NewString())
	if err != nil || message == nil {
		return err
	}
	_, err = a.append("user/message", message, json.RawMessage(`"append"`), nil)
	return err
}
