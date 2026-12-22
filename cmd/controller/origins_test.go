package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestAllowedOriginsComeFromProcessThenProfile(t *testing.T) {
	profile := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(profile, []byte("# CONTROLLER_ALLOWED_ORIGINS=https://comment.example\nHARNESS_RUNTIME=docker\nCONTROLLER_ALLOWED_ORIGINS=https://a.example,https://b.example:8443\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CONTROLLER_ALLOWED_ORIGINS", "")
	if err := os.Unsetenv("CONTROLLER_ALLOWED_ORIGINS"); err != nil {
		t.Fatal(err)
	}
	if got, err := allowedOrigins(profile); err != nil || !slices.Equal(got, []string{"https://a.example", "https://b.example:8443"}) {
		t.Fatal(got, err)
	}
	t.Setenv("CONTROLLER_ALLOWED_ORIGINS", "https://process.example")
	if got, err := allowedOrigins(profile); err != nil || !slices.Equal(got, []string{"https://process.example"}) {
		t.Fatal(got, err)
	}
	t.Setenv("CONTROLLER_ALLOWED_ORIGINS", "*")
	if _, err := allowedOrigins(profile); err == nil {
		t.Fatal("a wildcard was accepted")
	}
}
