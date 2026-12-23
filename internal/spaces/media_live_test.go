package spaces

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSpaceMediaLive(t *testing.T) {
	address := os.Getenv("KAMI_SPACE_MEDIA_LIVE")
	if address == "" {
		t.Skip("isolated native QA listener")
	}
	s, v, root := seedMediaDemo(t)
	listener, e := net.Listen("tcp", address)
	if e != nil {
		t.Fatal(e)
	}
	cfg, _ := json.Marshal(map[string]string{"spaceId": v.ID, "uploadPath": filepath.Join(root, "upload.png"), "backend": "http://" + listener.Addr().String()})
	if output := os.Getenv("KAMI_SPACE_MEDIA_CONFIG"); output != "" {
		if e = os.WriteFile(output, cfg, 0600); e != nil {
			t.Fatal(e)
		}
	}
	server := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second}
	defer server.Close()
	go server.Serve(listener)
	t.Log("Isolated Space media fixture ready; no model calls.")
	select {
	case <-t.Context().Done():
	case <-time.After(45 * time.Minute):
	}
}
