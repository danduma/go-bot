// Command codex-images lets a Go Bot Host create pictures with the Codex CLI
// that is already signed in on this computer. The Codex login stays here: the
// Host sends a prompt and reference pictures and receives one picture.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"go-bot/providers/image/codex"
)

const instruction = "Call the built-in image generation tool exactly once, then reply DONE. Do not use any other tool. " +
	"Attached pictures, if any, are the references for this request. The text after the line is only the picture description.\n---\n"

// Only picture generation stays available. A picture prompt must not be able
// to read files, run commands or reach connected apps on this computer.
// code_mode_host stays on because the picture tool is called through it.
var disabled = []string{"shell_tool", "unified_exec", "view_image", "apps", "plugins", "multi_agent", "browser_use",
	"browser_use_external", "computer_use", "in_app_browser", "hooks", "goals", "tool_suggest"}

var threadID = regexp.MustCompile(`^[0-9a-f-]{36}$`)

type server struct {
	binary, model, home string
	slots               chan struct{}
}

func (s *server) arguments(images []string) []string {
	args := []string{"exec", "--json", "--ephemeral", "--ignore-user-config", "--ignore-rules", "--skip-git-repo-check",
		"-s", "read-only", "-m", s.model, "-c", `model_reasoning_effort="low"`, "-c", `web_search="disabled"`, "-c", `approval_policy="never"`}
	for _, name := range disabled {
		args = append(args, "--disable", name)
	}
	for _, path := range images {
		args = append(args, "-i", path)
	}
	return append(args, "-") // The prompt arrives on stdin, never as an argument.
}

func (s *server) generate(ctx context.Context, input codex.Request) ([]byte, error) {
	dir, err := os.MkdirTemp("", "codex-images-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	var images []string
	for i, reference := range input.References {
		extension := ".png"
		if reference.MIMEType == "image/jpeg" {
			extension = ".jpg"
		}
		path := filepath.Join(dir, "reference-"+strconv.Itoa(i+1)+extension)
		if err := os.WriteFile(path, reference.Data, 0o600); err != nil {
			return nil, err
		}
		images = append(images, path)
	}
	command := exec.CommandContext(ctx, s.binary, s.arguments(images)...)
	command.Dir, command.Stdin = dir, bytes.NewReader([]byte(instruction+input.Prompt))
	command.WaitDelay = 5 * time.Second
	output, runErr := command.Output()
	var thread, message string
	for line := range bytes.Lines(output) {
		var event struct {
			Type     string `json:"type"`
			ThreadID string `json:"thread_id"`
			Message  string `json:"message"`
			Error    struct {
				Message string `json:"message"`
			} `json:"error"`
			Item struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
		}
		if json.Unmarshal(line, &event) != nil {
			continue
		}
		switch {
		case event.Type == "thread.started":
			thread = event.ThreadID
		case event.Type == "turn.failed":
			message = event.Error.Message
		case event.Type == "error":
			message = event.Message
		case event.Item.Type == "agent_message":
			message = event.Item.Text
		}
	}
	// Go Bot keeps its own copy, also when the request was cancelled.
	folder := filepath.Join(s.home, "generated_images", thread)
	if threadID.MatchString(thread) {
		defer os.RemoveAll(folder)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !threadID.MatchString(thread) {
		slog.Warn("codex did not start", "error", runErr)
		return nil, errors.New("Codex could not start. Check that it is signed in on the computer that runs Go Bot.")
	}
	files, _ := filepath.Glob(filepath.Join(folder, "*"))
	for _, path := range files {
		if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
			return data, nil
		}
	}
	if len([]rune(message)) > 400 {
		message = string([]rune(message)[:400])
	}
	if message == "" || message == "DONE" {
		message = "Codex finished without a picture."
	}
	return nil, errors.New(message)
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// The custom header keeps web pages open on this computer from calling us.
	if r.URL.Path != codex.Path || r.Method != http.MethodPost || r.Header.Get(codex.Header) == "" {
		http.NotFound(w, r)
		return
	}
	var input codex.Request
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 24<<20)).Decode(&input) != nil || input.Prompt == "" || len(input.Prompt) > 12000 || len(input.References) > 10 {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-r.Context().Done():
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), codex.Timeout)
	defer cancel()
	started := time.Now()
	data, err := s.generate(ctx, input)
	slog.Info("picture", "seconds", int(time.Since(started).Seconds()), "references", len(input.References), "ok", err == nil)
	response := codex.Response{Image: data}
	if err != nil {
		response.Error = err.Error()
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(response)
}

func main() {
	listen := flag.String("listen", "127.0.0.1:8091", "address")
	binary := flag.String("codex", "codex", "Codex CLI")
	model := flag.String("model", "gpt-6.3-astra", "model that calls the image tool")
	flag.Parse()
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			slog.Error("find home directory", "error", err)
			os.Exit(1)
		}
		home = filepath.Join(user, ".codex")
	}
	handler := &server{binary: *binary, model: *model, home: home, slots: make(chan struct{}, 2)}
	slog.Info("codex-images ready", "listen", *listen)
	if err := (&http.Server{Addr: *listen, Handler: handler, ReadHeaderTimeout: 5 * time.Second}).ListenAndServe(); err != nil {
		slog.Error("serve", "error", err)
		os.Exit(1)
	}
}
