package spacemarket

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"kami/internal/testsupport/spacemarketfixture"
)

func TestPublicSpaceMarketBrowser(t *testing.T) {
	if os.Getenv("RUN_SPACE_MARKET_BROWSER") != "1" {
		t.Skip("opt-in actual Host installation and browser/desktop checks")
	}
	store, account := stores(t, t.TempDir())
	address := os.Getenv("SPACE_MARKET_CATALOG")
	if address == "" {
		address = spacemarketfixture.Serve(t, false)
	}
	s := New(t.Context(), store, account, address)
	defer s.Close()
	if err := s.Remote.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	market, space := s.Handler(), store.Handler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == Path || strings.HasPrefix(r.URL.Path, Path+"/") {
			market.ServeHTTP(w, r)
		} else {
			space.ServeHTTP(w, r)
		}
	}))
	defer server.Close()
	script, _ := filepath.Abs("../../desktop/scripts/space-market-smoke.cjs")
	command := exec.CommandContext(t.Context(), "node", script)
	command.Env = append(os.Environ(), "SPACES_BACKEND="+server.URL)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	if err := command.Run(); err != nil {
		t.Fatal(err)
	}
	rows, err := store.List(t.Context())
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if _, err := os.Stat(filepath.Join(rows[0].ProjectPath, "app.js")); err != nil {
		t.Fatal("source missing", err)
	}
	if _, err := os.Stat(filepath.Join(rows[0].ProjectPath, "dist")); !os.IsNotExist(err) {
		t.Fatal("dist is not required in installed source", err)
	}
	d, err := store.ReadData(t.Context(), rows[0].ID)
	if err != nil || !strings.Contains(string(d.Value), "Osaka") {
		t.Fatal("SDK JSON did not persist", d, err)
	}
}
