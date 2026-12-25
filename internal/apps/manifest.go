package apps

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
)

const (
	manifestFile     = "kami.json"
	maxManifestBytes = 1 << 20
)

// manifest returns the live build's kami.json, or nil. It is read from the build, or
// from the project saved with that build if the build tool did not copy the file. Both
// are fixed copies: editing the project changes nothing until it is published. It needs
// appMu.
func (s *Store) manifest(id string) ([]byte, error) {
	index, err := s.readIndex(id)
	if err != nil || index.live() == "" {
		return nil, err
	}
	build, err := s.readBuild(id, index.live())
	if err != nil {
		return nil, err
	}
	var manifest File
	if at := slices.IndexFunc(build.Files, func(file File) bool { return file.Path == manifestFile }); at >= 0 {
		manifest = build.Files[at]
	} else {
		source, err := s.sourceFiles(id, index.Builds[0].Source)
		if err != nil {
			return nil, err
		}
		at := slices.IndexFunc(source, func(file sourceFile) bool { return file.Path == manifestFile && file.Link == "" })
		if at < 0 {
			return nil, nil
		}
		manifest = source[at].File
	}
	if manifest.Size > maxManifestBytes {
		return nil, fmt.Errorf("%w: kami.json is too large", ErrInvalid)
	}
	return os.ReadFile(s.blobPath(id, manifest.SHA256))
}

// NetworkAddresses returns the outside addresses that an App's kami.json lists.
func (s *Store) NetworkAddresses(ctx context.Context, id string) ([]string, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return nil, err
	}
	s.appMu.RLock()
	defer s.appMu.RUnlock()
	raw, err := s.manifest(id)
	if err != nil || raw == nil {
		return nil, err
	}
	var content FetchManifest
	if err := json.Unmarshal(raw, &content); err != nil {
		return nil, fmt.Errorf("%w: kami.json: %w", ErrInvalid, err)
	}
	return content.Network, nil
}
