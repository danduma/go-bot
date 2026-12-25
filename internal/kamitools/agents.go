package kamitools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

// `kami agents` uses the socket of the tools, but its operations are no tools: the CLIs do
// not see them, and a command of any length can run through a connection.

const (
	agentsPath = "/agents"
	shellPath  = "/agents/shell"
	shellProto = "kami-shell"
)

// ShellRequest names a CLI to run by hand: on an account, or on the first that can work.
type ShellRequest struct {
	Account   string   `json:"account,omitempty"` // its id or name
	Default   string   `json:"default,omitempty"` // a CLI
	Folder    string   `json:"folder"`
	Arguments []string `json:"arguments"`
}

// AgentCommands are what one caller may do with the agents.
type AgentCommands interface {
	Do(ctx context.Context, name string, arguments json.RawMessage) (any, error)
	Shell(ctx context.Context, r ShellRequest, in io.Reader, out, errOut io.Writer) (int, error)
}

// WithAgents adds `kami agents` to the handler of the tools. resolve must check the caller
// on every request.
func WithAgents(resolve func(context.Context, string) (AgentCommands, error), tools http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != agentsPath && r.URL.Path != shellPath {
			tools.ServeHTTP(w, r)
			return
		}
		token := r.Header.Get(SessionHeader)
		if token == "" {
			http.Error(w, "session required", http.StatusUnauthorized)
			return
		}
		commands, err := resolve(r.Context(), token)
		if err != nil {
			http.Error(w, "this session is over, or it cannot use agents", http.StatusUnauthorized)
			return
		}
		if r.URL.Path == shellPath {
			serveShell(w, r, commands)
			return
		}
		var call Call
		if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), ToolTimeout)
		defer cancel()
		value, err := commands.Do(ctx, call.Name, call.Arguments)
		if err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(value)
	})
}

// Agents does one operation of `kami agents` and returns its JSON.
func (c *Client) Agents(ctx context.Context, name string, arguments any) (json.RawMessage, error) {
	raw, err := json.Marshal(arguments)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(Call{Name: name, Arguments: raw})
	if err != nil {
		return nil, err
	}
	request, err := c.agentsRequest(ctx, agentsPath, data)
	if err != nil {
		return nil, err
	}
	response, err := c.http.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, refusal(response)
	}
	var value json.RawMessage
	return value, json.NewDecoder(response.Body).Decode(&value)
}

func (c *Client) agentsRequest(ctx context.Context, path string, data []byte) (*http.Request, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://kami"+path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	request.Header.Set(SessionHeader, c.session)
	request.Header.Set("Content-Type", "application/json")
	return request, nil
}

func refusal(response *http.Response) error {
	text, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	return errors.New(string(bytes.TrimSpace(text)))
}

// The connection of a shell carries frames in both directions: one byte for the kind, four
// for the length, and the content.
const (
	frameInput  = 'i' // to the CLI; an empty one ends its input
	frameOutput = 'o'
	frameErrors = 'e'
	frameTaken  = 't' // the CLI has read one frame of input
	frameExit   = 'x' // the exit code; the last frame
	frameFailed = 'f' // Kami could not run it; the last frame

	maxFrame = 64 << 10
	// maxUnread is how many frames of input can be on their way. The caller waits after
	// that, so the server can always read on and hears at once when the caller has gone.
	maxUnread = 16
)

type frames struct {
	mu   sync.Mutex
	conn net.Conn
}

func (f *frames) write(kind byte, data []byte) error {
	frame := make([]byte, 5+len(data))
	frame[0] = kind
	binary.BigEndian.PutUint32(frame[1:], uint32(len(data)))
	copy(frame[5:], data)
	f.mu.Lock()
	defer f.mu.Unlock()
	_, err := f.conn.Write(frame)
	return err
}

func readFrame(from io.Reader) (kind byte, data []byte, err error) {
	var head [5]byte
	if _, err := io.ReadFull(from, head[:]); err != nil {
		return 0, nil, err
	}
	size := binary.BigEndian.Uint32(head[1:])
	if size > maxFrame {
		return 0, nil, errors.New("a message of the shell is too long")
	}
	data = make([]byte, size)
	_, err = io.ReadFull(from, data)
	return head[0], data, err
}

// frameWriter sends what is written to it as frames of one kind.
type frameWriter struct {
	*frames
	kind byte
}

func (w frameWriter) Write(data []byte) (int, error) {
	written := 0
	for len(data) > written {
		part := data[written:min(len(data), written+maxFrame)]
		if err := w.write(w.kind, part); err != nil {
			return written, err
		}
		written += len(part)
	}
	return written, nil
}

// inputWriter sends input no faster than the CLI reads it.
type inputWriter struct {
	frameWriter
	ctx    context.Context
	unread chan struct{} // has one item for each frame on its way
}

func (w inputWriter) Write(data []byte) (int, error) {
	written := 0
	for len(data) > written {
		select {
		case w.unread <- struct{}{}:
		case <-w.ctx.Done():
			return written, w.ctx.Err()
		}
		n, err := w.frameWriter.Write(data[written:min(len(data), written+maxFrame)])
		if written += n; err != nil {
			return written, err
		}
	}
	return written, nil
}

func serveShell(w http.ResponseWriter, r *http.Request, commands AgentCommands) {
	var request ShellRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil || r.Header.Get("Upgrade") != shellProto {
		http.Error(w, "invalid shell request", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	conn, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, "the shell needs a connection of its own", http.StatusInternalServerError)
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Time{})
	if _, err := fmt.Fprintf(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: %s\r\n\r\n", shellProto); err != nil {
		return
	}
	out := &frames{conn: conn}
	in, feed := io.Pipe()
	defer in.Close()
	unread := make(chan []byte, maxUnread+1) // The end of the input has a place too.
	go func() {
		defer feed.Close()
		for data := range unread {
			if len(data) == 0 {
				_ = feed.Close()
				continue
			}
			_, _ = feed.Write(data) // Fails when the CLI has ended.
			_ = out.write(frameTaken, nil)
		}
	}()
	go func() {
		defer close(unread)
		// Without its caller nobody reads what the CLI says, so it is stopped. The end of
		// its input alone does not end it.
		defer cancel()
		for {
			kind, data, err := readFrame(buffered)
			if err != nil {
				return
			}
			if kind == frameInput {
				unread <- data
			}
		}
	}()
	code, err := commands.Shell(ctx, request, in, frameWriter{out, frameOutput}, frameWriter{out, frameErrors})
	if err != nil {
		text := []byte(err.Error())
		_ = out.write(frameFailed, text[:min(len(text), maxFrame)])
		return
	}
	_ = out.write(frameExit, binary.BigEndian.AppendUint32(nil, uint32(code)))
}

// Shell runs a CLI by hand and returns its exit code. When ctx ends, so does the CLI.
func (c *Client) Shell(ctx context.Context, r ShellRequest, in io.Reader, out, errOut io.Writer) (int, error) {
	data, err := json.Marshal(r)
	if err != nil {
		return 0, err
	}
	request, err := c.agentsRequest(ctx, shellPath, data)
	if err != nil {
		return 0, err
	}
	request.Header.Set("Connection", "Upgrade")
	request.Header.Set("Upgrade", shellProto)
	conn, err := c.dial(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { _ = conn.Close() })()
	if err := request.Write(conn); err != nil {
		return 0, err
	}
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, request)
	if err != nil {
		return 0, err
	}
	if response.StatusCode != http.StatusSwitchingProtocols {
		return 0, refusal(response)
	}
	send, unread := &frames{conn: conn}, make(chan struct{}, maxUnread)
	sending, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		if in != nil {
			_, _ = io.Copy(inputWriter{frameWriter{send, frameInput}, sending, unread}, in)
		}
		_ = send.write(frameInput, nil)
	}()
	for {
		kind, data, err := readFrame(reader)
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if err != nil {
			return 0, fmt.Errorf("Kami ended the connection: %w", err)
		}
		switch kind {
		case frameOutput:
			_, err = out.Write(data)
		case frameErrors:
			_, err = errOut.Write(data)
		case frameTaken:
			select {
			case <-unread:
			default:
			}
		case frameFailed:
			return 0, errors.New(string(data))
		case frameExit:
			if len(data) != 4 {
				return 0, errors.New("Kami sent no exit code")
			}
			return int(int32(binary.BigEndian.Uint32(data))), nil
		}
		if err != nil {
			return 0, err // As when the output is a closed pipe.
		}
	}
}
