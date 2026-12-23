package spaces

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/evanw/esbuild/pkg/api"
)

func publishTestHTML(t *testing.T, s *Store, ctx context.Context, id, document string) (Space, error) {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte(document), 0600); err != nil {
		t.Fatal(err)
	}
	return s.PublishFiles(ctx, id, root, ".")
}

// Test fixtures build with an ordinary bundler before calling the engine. The
// production engine does not import esbuild or know React/TSX.
func publishTestReact(t *testing.T, s *Store, ctx context.Context, id, source, css string) (Space, error) {
	t.Helper()
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "App.tsx"), []byte(source), 0600)
	return publishTestProject(t, s, ctx, id, root, "App.tsx", css)
}
func publishTestProject(t *testing.T, s *Store, ctx context.Context, id, root, entry, css string) (Space, error) {
	t.Helper()
	modules, _ := filepath.Abs("../../build/spaces/node_modules")
	if _, err := os.Stat(filepath.Join(modules, "react")); err != nil {
		t.Skip("npm ci --prefix build/spaces for browser fixtures")
	}
	sdk, _ := filepath.Abs("../../build/spaces/sdk/index.jsx")
	plugin := api.Plugin{Name: "fixture-sdk", Setup: func(b api.PluginBuild) {
		b.OnResolve(api.OnResolveOptions{Filter: "^@kami/spaces$"}, func(api.OnResolveArgs) (api.OnResolveResult, error) { return api.OnResolveResult{Path: sdk}, nil })
	}}
	dist := filepath.Join(root, "dist")
	if css != "" {
		os.WriteFile(filepath.Join(root, "fixture.css"), []byte(css), 0600)
	}
	code := fmt.Sprintf("import React from 'react';import {createRoot} from 'react-dom/client';import App from './%s';createRoot(document.getElementById('root')).render(React.createElement(App));", filepath.ToSlash(entry))
	if css != "" {
		code = "import './fixture.css';" + code
	}
	result := api.Build(api.BuildOptions{Stdin: &api.StdinOptions{Contents: code, ResolveDir: root, Loader: api.LoaderJS}, NodePaths: []string{modules}, Outfile: filepath.Join(dist, "app.js"), Bundle: true, Write: true, Format: api.FormatIIFE, Platform: api.PlatformBrowser, JSX: api.JSXTransform, Define: map[string]string{"process.env.NODE_ENV": `"production"`}, Loader: map[string]api.Loader{".png": api.LoaderFile, ".jpg": api.LoaderFile, ".mp4": api.LoaderFile, ".txt": api.LoaderFile, ".glb": api.LoaderFile}, Plugins: []api.Plugin{plugin}, LogLevel: api.LogLevelSilent})
	if len(result.Errors) > 0 {
		return Space{}, fmt.Errorf("fixture build: %s", result.Errors[0].Text)
	}
	html := `<!doctype html><html><head><meta charset="utf-8"><link rel="stylesheet" href="./app.css"></head><body><div id="root"></div><script src="./app.js"></script></body></html>`
	if _, err := os.Stat(filepath.Join(dist, "app.css")); os.IsNotExist(err) {
		os.WriteFile(filepath.Join(dist, "app.css"), nil, 0600)
	}
	os.WriteFile(filepath.Join(dist, "index.html"), []byte(html), 0600)
	return s.PublishFiles(ctx, id, root, "dist")
}
