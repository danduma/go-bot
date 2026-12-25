package speech

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"strings"
)

// MultipartRequest builds a request without opening a connection.
func MultipartRequest(ctx context.Context, endpoint string, a Audio, fields map[string]string) (*http.Request, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("file", "dictation.wav")
	if err != nil {
		return nil, err
	}
	if _, err = file.Write(a.WAV); err != nil {
		return nil, err
	}
	if a.Language != "" {
		fields["language"] = strings.Split(a.Language, "-")[0]
	}
	if len(a.Hints) > 0 {
		fields["prompt"] = strings.Join(a.Hints, ", ")
	}
	for k, v := range fields {
		if err = form.WriteField(k, v); err != nil {
			return nil, err
		}
	}
	if err = form.Close(); err != nil {
		return nil, err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err == nil {
		r.Header.Set("Content-Type", form.FormDataContentType())
	}
	return r, err
}
func ReadJSON(r *http.Response, emit func(Update) error) error {
	defer r.Body.Close()
	if r.StatusCode < 200 || r.StatusCode >= 300 {
		return fmt.Errorf("speech provider status %d", r.StatusCode)
	}
	var result struct {
		Text *string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&result); err != nil {
		return err
	}
	if result.Text == nil {
		return fmt.Errorf("speech provider response has no text")
	}
	return emit(Update{Text: *result.Text, Final: true})
}
