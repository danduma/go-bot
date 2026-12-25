package appmarket

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"kami/internal/testsupport/appmarketfixture"
)

func TestPublicAppMarketBrowser(t *testing.T) {
	if os.Getenv("RUN_APP_MARKET_BROWSER") != "1" {
		t.Skip("opt-in actual Host installation and browser/desktop checks")
	}
	store, account := stores(t, t.TempDir())
	address := os.Getenv("APP_MARKET_CATALOG")
	if address == "" {
		address = appmarketfixture.Serve(t, false)
	}
	s := New(t.Context(), store, account, address)
	defer s.Close()
	if err := s.Remote.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	market, app := s.Handler(), store.Handler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == Path || strings.HasPrefix(r.URL.Path, Path+"/") {
			market.ServeHTTP(w, r)
		} else {
			app.ServeHTTP(w, r)
		}
	}))
	defer server.Close()
	script, _ := filepath.Abs("../../desktop/scripts/app-market-smoke.cjs")
	command := exec.CommandContext(t.Context(), "node", script)
	command.Env = append(os.Environ(), "APPS_BACKEND="+server.URL)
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
	d, err := store.GetRecord(t.Context(), rows[0].ID, "trips", "current")
	if err != nil || !strings.Contains(string(d.Value), "Osaka") {
		t.Fatal("SDK trip record did not persist", d, err)
	}
}
