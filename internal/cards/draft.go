package cards

// Draft is a message that waits for the owner to send it. The Host makes it from a
// saved approval request, so ID and Hash are those of the request, and Send in the
// app is the approval. No tool can make one.
type Draft struct {
	ID      string `json:"id"`
	Hash    string `json:"hash"`
	Account string `json:"account,omitempty"`
	DraftText
	Attachments []string `json:"attachments,omitempty"` // File names.
}

// DraftText is what the owner can edit before sending.
type DraftText struct {
	To      string `json:"to"`
	Cc      string `json:"cc,omitempty"`
	Bcc     string `json:"bcc,omitempty"`
	Subject string `json:"subject,omitempty"`
	Body    string `json:"body"`
}
