package apps

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAppMediaLive(t *testing.T) {
	address := os.Getenv("KAMI_APP_MEDIA_LIVE")
	if address == "" {
		t.Skip("isolated native QA listener")
	}
	s, v, root := seedMediaDemo(t)
	listener, e := net.Listen("tcp", address)
	if e != nil {
		t.Fatal(e)
	}
	cfg, _ := json.Marshal(map[string]string{"appId": v.ID, "uploadPath": filepath.Join(root, "upload.png"), "backend": "http://" + listener.Addr().String()})
	if output := os.Getenv("KAMI_APP_MEDIA_CONFIG"); output != "" {
		if e = os.WriteFile(output, cfg, 0600); e != nil {
			t.Fatal(e)
		}
	}
	server := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second}
	defer server.Close()
	go server.Serve(listener)
	t.Log("Isolated App media fixture ready; no model calls.")
	select {
	case <-t.Context().Done():
	case <-time.After(45 * time.Minute):
	}
}
