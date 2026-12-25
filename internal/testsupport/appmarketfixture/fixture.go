// Package appmarketfixture serves a deterministic catalog and installable app
// for integration checks. It is not a public App or a production dependency.
package appmarketfixture

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Serve returns a catalog URL accessible either from this process or Docker.
func Serve(t testing.TB, docker bool) string {
	t.Helper()
	const html = `<!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="stylesheet" href="./styles.css"></head><body><main class="workspace"><h1>Your own little app</h1><label>Destination<input id="destination"></label><label>Place to visit<input id="place"></label><button id="add">Add a place</button><ul id="places"></ul><p id="status"></p></main><script type="module" src="./app.js"></script></body></html>`
	const script = `const trips=window.kami.records.collection('trips'), saved=await trips.list();
const trip=saved.find(record=>record.id==='current')?.value||{destination:'',places:[]};
const destination=document.querySelector('#destination'),place=document.querySelector('#place'),list=document.querySelector('#places'),status=document.querySelector('#status');
destination.value=trip.destination;
function render(){list.replaceChildren(...trip.places.map(text=>{const li=document.createElement('li');li.textContent=text;return li}));}
render();
document.querySelector('#add').onclick=async()=>{trip.destination=destination.value;trip.places.push(place.value);await trips.put(trip,'current');render();status.textContent='Saved to your app';};`
	const css = `.workspace{max-width:600px;margin:24px auto;padding:24px;font-family:system-ui}label{display:block;margin:16px 0}input{display:block;max-width:100%;padding:10px}button{padding:12px}`
	var archive bytes.Buffer
	z := zip.NewWriter(&archive)
	for name, body := range map[string]string{
		"project/app.js": script, "project/index.html": html, "project/styles.css": css,
		"app/app.js": script, "app/index.html": html, "app/styles.css": css,
	} {
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	picture, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	var origin string
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog.json":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"id": "travel-planner", "name": map[string]string{"en": "Trip planner"},
				"summary": map[string]string{"en": "A test itinerary"}, "description": map[string]string{"en": "Deterministic installation fixture."},
				"icon": "map", "maintainer": "Kami tests", "license": "MIT", "sourceUrl": origin + "/source",
				"packageId": "fixture-1", "packageUrl": origin + "/trip.zip", "size": archive.Len(),
				"assetBase": origin + "/", "screenshots": []string{"cover.png"},
			}})
		case "/trip.zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(archive.Bytes())
		case "/cover.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(picture)
		default:
			http.NotFound(w, r)
		}
	}))
	if docker {
		listener, err := net.Listen("tcp", "0.0.0.0:0")
		if err != nil {
			t.Fatal(err)
		}
		_ = server.Listener.Close()
		server.Listener = listener
	}
	server.Start()
	t.Cleanup(server.Close)
	origin = server.URL
	if docker {
		origin = fmt.Sprintf("http://host.docker.internal:%d", server.Listener.Addr().(*net.TCPAddr).Port)
	}
	return origin + "/catalog.json"
}
