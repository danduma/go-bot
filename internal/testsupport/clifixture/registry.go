package clifixture

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Registry stands in for the places that CLIs are installed from: npm's registry and
// the vendors' own addresses. The real npm installs from it.
type Registry struct {
	URL string
	// Client reaches the registry under every address, such as a vendor's.
	Client *http.Client

	mu        sync.Mutex
	packages  map[string]map[string]object // by name and version, npm's description
	files     map[string][]byte            // by path
	vendors   map[string]any               // answers by the full address
	fault     Fault
	only      string
	downloads int
}

type object = map[string]any

// Fault is how the server fails.
type Fault string

const (
	Fine  Fault = ""
	Down  Fault = "down"  // nothing is answered as it should
	Gone  Fault = "gone"  // versions are listed, but their files are missing
	Half  Fault = "half"  // the connection ends in the middle of a file
	Stall Fault = "stall" // nothing more comes after the middle of a file
	Wrong Fault = "wrong" // a file has the right length and other content
)

// NewRegistry starts one that ends with the test.
func NewRegistry(t testing.TB) *Registry {
	t.Helper()
	listener := Listen()
	r := &Registry{URL: "http://" + listener.Addr().String(), packages: map[string]map[string]object{}, files: map[string][]byte{}, vendors: map[string]any{}}
	r.Client = ClientOf(r.URL)
	server := &http.Server{Handler: http.HandlerFunc(r.serve)}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return r
}

// Listen takes a port that programs for channels can reach, which are those that the
// system does not hand out by itself.
func Listen() net.Listener {
	for tries := 1; ; tries++ {
		listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", 20000+rand.IntN(10000)))
		if err == nil {
			return listener
		}
		if tries == 100 {
			panic(err)
		}
	}
}

// ClientOf returns the Client of a registry in another process.
func ClientOf(address string) *http.Client { return &http.Client{Transport: redirect{address}} }

// redirect sends every request to the registry and tells it the address meant.
type redirect struct{ to string }

func (d redirect) RoundTrip(request *http.Request) (*http.Response, error) {
	target, err := url.Parse(d.to)
	if err != nil {
		return nil, err
	}
	request = request.Clone(request.Context())
	if request.URL.Host != target.Host {
		request.Header.Set("X-Meant", request.URL.String())
	}
	request.URL.Scheme, request.URL.Host = target.Scheme, target.Host
	return http.DefaultTransport.RoundTrip(request)
}

// File is one in a package or an archive. A Program can be run.
type File struct {
	Content string
	Program bool
}

// Publish adds a version of an npm package. more goes into its package.json.
func (r *Registry) Publish(name, version string, files map[string]File, more map[string]any) {
	description := object{"name": name, "version": version}
	maps.Copy(description, more)
	encoded, _ := json.Marshal(description)
	all := map[string]File{"package.json": {Content: string(encoded)}}
	maps.Copy(all, files)
	archive := Archive(all, "package/")
	path := "/" + name + "/-/" + version + ".tgz"
	sum := sha512.Sum512(archive)
	description["dist"] = object{"tarball": r.URL + path, "integrity": "sha512-" + base64.StdEncoding.EncodeToString(sum[:])}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.files[path] = archive
	if r.packages[name] == nil {
		r.packages[name] = map[string]object{}
	}
	r.packages[name][version] = description
}

// Latest makes a published version the one that npm installs by itself.
func (r *Registry) Latest(name, version string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.packages[name]["latest"] = r.packages[name][version]
}

// Offer adds a download at a vendor's address and returns its sha512.
func (r *Registry) Offer(address string, archive []byte) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.files[address] = archive
	sum := sha512.Sum512(archive)
	return hex.EncodeToString(sum[:])
}

// Answer sets what a vendor's address returns, as JSON.
func (r *Registry) Answer(address string, value any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.vendors[address] = value
}

// Fail makes the server fail from now on.
func (r *Registry) Fail(fault Fault) { r.FailFor("", fault) }

// FailFor makes it fail for files whose address contains only.
func (r *Registry) FailFor(only string, fault Fault) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fault, r.only = fault, only
}

// Downloads counts the files that were asked for.
func (r *Registry) Downloads() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.downloads
}

func (r *Registry) serve(w http.ResponseWriter, request *http.Request) {
	path := request.URL.Path
	if meant := request.Header.Get("X-Meant"); meant != "" {
		path = meant
	}
	r.mu.Lock()
	fault := r.fault
	if !strings.Contains(path, r.only) {
		fault = Fine
	}
	file, isFile := r.files[path]
	if isFile {
		r.downloads++
	}
	var answer any
	if value, found := r.vendors[path]; found {
		answer = value
	} else if name, isLatest := strings.CutSuffix(strings.TrimPrefix(path, "/"), "/latest"); isLatest && r.packages[name] != nil {
		answer = r.packages[name]["latest"]
	} else if versions := r.packages[name]; versions != nil {
		listed := maps.Clone(versions)
		tags := object{}
		if latest := listed["latest"]; latest != nil {
			tags["latest"] = latest["version"]
		}
		delete(listed, "latest")
		answer = object{"name": name, "versions": listed, "dist-tags": tags}
	}
	encoded, _ := json.Marshal(answer)
	r.mu.Unlock()

	switch {
	case fault == Down:
		http.Error(w, "out of order", http.StatusServiceUnavailable)
	case isFile && fault != Gone:
		r.send(w, request, file, fault)
	case answer != nil:
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(encoded)
	default:
		http.NotFound(w, request)
	}
}

func (r *Registry) send(w http.ResponseWriter, request *http.Request, file []byte, fault Fault) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprint(len(file)))
	switch fault {
	case Wrong:
		file = slices.Clone(file)
		file[len(file)/2] ^= 0xff
	case Half, Stall:
		_, _ = w.Write(file[:len(file)/2])
		_ = http.NewResponseController(w).Flush()
		if fault == Stall {
			<-request.Context().Done()
		}
		panic(http.ErrAbortHandler) // ends the connection
	}
	_, _ = w.Write(file)
}

// Archive packs files as npm and the vendors do.
func Archive(files map[string]File, folder string) []byte {
	var out bytes.Buffer
	compressed := gzip.NewWriter(&out)
	archive := tar.NewWriter(compressed)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		mode := int64(0o644)
		if files[name].Program {
			mode = 0o755
		}
		// Writing to memory cannot fail.
		_ = archive.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: folder + name, Mode: mode, Size: int64(len(files[name].Content))})
		_, _ = io.WriteString(archive, files[name].Content)
	}
	_ = archive.Close()
	_ = compressed.Close()
	return out.Bytes()
}

// NPM returns the command that runs npm on this computer, or skips the test.
func NPM(t testing.TB) []string {
	t.Helper()
	node, nodeErr := exec.LookPath("node")
	npm, npmErr := exec.LookPath("npm")
	if npmErr == nil {
		npm, npmErr = filepath.EvalSymlinks(npm)
	}
	if err := errors.Join(nodeErr, npmErr); err != nil {
		t.Skip("needs Node with npm: ", err)
	}
	return []string{node, npm}
}
