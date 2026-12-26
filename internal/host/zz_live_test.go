package host

import (
	"bufio"
	"encoding/json"
	sessionformat "kami/harness/session"
	"os"
	"strings"
	"testing"
)

func TestZZLive(t *testing.T) {
	f, err := os.Open(os.Getenv("ZZ"))
	if err != nil {
		t.Skip()
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<26)
	var ev []sessionformat.Event
	for sc.Scan() {
		var e sessionformat.Event
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			ev = append(ev, e)
		}
	}
	r, err := savedConnectRequest(ev, "call_60b30efedb8c4125ab5ee30c9474fa86")
	t.Log(len(ev), r.Service, strings.Contains(r.Continuation, `"Gmail"`), err)
}
