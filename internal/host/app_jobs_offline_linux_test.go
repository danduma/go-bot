//go:build linux

package host

import (
	"encoding/json"
	"maps"
	"net"
	"os"
	"testing"

	"kami/internal/approvals"
	"kami/internal/apps"
	"kami/internal/executor"
)

// networkScript tries the network directly, and then what a job has from Kami.
const networkScript = `
import net from 'node:net'
import dgram from 'node:dgram'
import { execFileSync } from 'node:child_process'
const seen = {}
const attempt = async (name, run) => { try { await run(); seen[name] = 'worked' } catch (error) { seen[name] = String(error.code ?? error.message) } }
const connect = "require('node:net').connect(18475, '127.0.0.1').on('connect', () => process.exit(0)).on('error', () => process.exit(7))"
await attempt('tcp', () => new Promise((resolve, reject) => { const s = net.connect(18475, '127.0.0.1', () => { s.destroy(); resolve() }); s.on('error', reject) }))
await attempt('udp', () => new Promise((resolve, reject) => { const s = dgram.createSocket('udp4'); s.on('error', reject)
  s.send('a', 18475, '127.0.0.1', error => { error ? reject(error) : resolve(); s.close() }) }))
await attempt('fetch', () => fetch('http://127.0.0.1:18475/').catch(error => { throw error.cause ?? error }))
await attempt('child', () => { try { execFileSync(process.execPath, ['-e', connect]) } catch (error) { throw new Error('exit ' + error.status) } })
await attempt('kami', async () => {
  const answer = await kami.fetch('http://192.168.77.10:8123/lamp', { method: 'POST', key: 'lights' })
  if (!answer.pending) throw new Error(JSON.stringify(answer))
})
await kami.records.collection('seen').put(seen, 'one')`

// This runs in the Host's image, as root and with the limits that the kernel applies. A
// change with a key waits for the owner, so nothing leaves the computer.
func TestAMarketJobReachesTheNetworkOnlyThroughKami(t *testing.T) {
	if os.Geteuid() != 0 || executor.SandboxSupport() != nil {
		t.Skip("needs root and Landlock")
	}
	builder, err := executor.NewVerifiedBuilder("container")
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:18475")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"))
			_ = conn.Close()
		}
	}()
	f := newAppJobsFixture(t, shortFolder(t, "/root"), builder)
	origin := func() approvals.Origin { return approvals.Origin{Chat: f.account.Snapshot().MainSessionID} }
	f.service = f.host.service(newAppFetch(f.store, f.account, f.desk, origin, appNetwork{}), nil)

	own := f.publishJob(networkScript)
	market := (&connected{appJobsFixture: f}).installJob(networkScript)
	for _, app := range []apps.App{own, market} {
		f.call("PUT", "/v1/apps/"+app.ID+"/fetch-keys/lights", `{"address":"http://192.168.77.10:8123","header":"X-Api-Key","value":"synthetic"}`, 200)
	}
	f.grant(market, `{"allowJobs":true,"networkOrigins":["http://192.168.77.10:8123"]}`)
	f.start()
	saw := func(app apps.App) map[string]string {
		t.Helper()
		if job := f.ran(app); job.LastError != "" {
			t.Fatal(job.LastError)
		}
		record, err := f.store.GetRecord(t.Context(), app.ID, "seen", "one")
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]string
		if err := json.Unmarshal(record.Value, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got, want := saw(own), (map[string]string{"tcp": "worked", "udp": "worked", "fetch": "worked", "child": "worked", "kami": "worked"}); !maps.Equal(got, want) {
		t.Errorf("own app: %v", got)
	}
	if got, want := saw(market), (map[string]string{"tcp": "EPERM", "udp": "EPERM", "fetch": "EPERM", "child": "exit 7", "kami": "worked"}); !maps.Equal(got, want) {
		t.Errorf("market app: %v", got)
	}
}
