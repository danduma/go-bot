package clifixture

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Registry stands in for the places that CLIs are installed from: npm's registry and
// the vendors' own addresses.
type Registry struct {
	URL string
	// Client sends every request here, whatever its address.
	Client *http.Client

	mu        sync.Mutex
	files     map[string][]byte // by address
	vendors   map[string]any    // answers by address
	moved     map[string]string // addresses that lead to others
	fault     Fault
	only      string
	downloads int
}

// Fault is how the server fails.
type Fault string

const (
	Fine  Fault = ""
	Down  Fault = "down"  // nothing is answered as it should
	Gone  Fault = "gone"  // versions are listed, but their files are missing
	Half  Fault = "half"  // the connection ends in the middle of a file
	Stall Fault = "stall" // nothing more comes after the middle of a file
	Wrong Fault = "wrong" // a file has the right length and other content
	Slow  Fault = "slow"  // a byte now and then
)

// NewRegistry starts one that ends with the test.
func NewRegistry(t testing.TB) *Registry {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &Registry{URL: "http://" + listener.Addr().String(), files: map[string][]byte{}, vendors: map[string]any{}, moved: map[string]string{}}
	r.Client = ClientOf(r.URL)
	server := &http.Server{Handler: http.HandlerFunc(r.serve)}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return r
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
	request.Header.Set("X-Meant", request.URL.String())
	request.URL.Scheme, request.URL.Host = target.Scheme, target.Host
	return http.DefaultTransport.RoundTrip(request)
}

// File is one in a package or an archive. A Program can be run.
type File struct {
	Content string
	Program bool
}

const npm = "https://registry.npmjs.org/"

// Publish adds a version of an npm package.
func (r *Registry) Publish(name, version string, files map[string]File) {
	address := npm + name + "/-/" + version + ".tgz"
	sum, _ := hex.DecodeString(r.Offer(address, Archive(files, "package/")))
	r.Answer(npm+name+"/"+version, map[string]any{"name": name, "version": version,
		"dist": map[string]string{"tarball": address, "integrity": "sha512-" + base64.StdEncoding.EncodeToString(sum)}})
}

// Offer adds a download at a vendor's address and returns its sha512.
func (r *Registry) Offer(address string, archive []byte) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.files[address] = archive
	sum := sha512.Sum512(archive)
	return hex.EncodeToString(sum[:])
}

// Move makes an address lead to another one, or no longer if that is empty.
func (r *Registry) Move(address, to string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.moved[address] = to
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
	path := request.Header.Get("X-Meant")
	r.mu.Lock()
	fault := r.fault
	if !strings.Contains(path, r.only) {
		fault = Fine
	}
	file, isFile := r.files[path]
	if isFile {
		r.downloads++
	}
	answer, isAnswer := r.vendors[path]
	moved := r.moved[path]
	encoded, _ := json.Marshal(answer)
	r.mu.Unlock()

	switch {
	case fault == Down:
		http.Error(w, "out of order", http.StatusServiceUnavailable)
	case moved != "":
		http.Redirect(w, request, moved, http.StatusFound)
	case isFile && fault != Gone:
		r.send(w, request, file, fault)
	case isAnswer:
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
	case Slow:
		for _, each := range file {
			if _, err := w.Write([]byte{each}); err != nil {
				return
			}
			_ = http.NewResponseController(w).Flush()
			time.Sleep(20 * time.Millisecond)
		}
		return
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
