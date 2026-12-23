package plugins

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"kami/plugin"
)

func TestPluginStreamUsesNotificationsAndHostSource(t *testing.T) {
	hub := plugin.NewStreamHub()
	events, stop := hub.Subscribe()
	defer stop()
	r := bridgeFixture(t, `export const inject=['host'];export async function apply(ctx){
 const stream=await ctx.host.streams.register({name:'browser',request:(input)=>({accepted:true,input})});
 await ctx.host.tools.register({name:'push',description:'Push a large frame',inputSchema:{type:'object'},async execute(){
 const value=stream.publish({type:'session.event',session:'travel',event:{type:'frame',data:'a'.repeat(2*1024*1024)}});
 if(value!==undefined)throw Error('publish is not fire-and-forget');
 return {content:[{type:'text',text:'pushed'}]}
 }})
}`, func(c *RuntimeConfig) { c.Streams = hub })
	if _, err := r.Apply(t.Context(), []hostPluginInstance{{ID: "browser", Package: "fixture", Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	reply, err := hub.Request(t.Context(), "browser", "browser", json.RawMessage(`{"action":"select-tab"}`))
	if err != nil || !strings.Contains(string(reply), `"accepted":true`) {
		t.Fatal(string(reply), err)
	}

	tools, err := r.Tools(t.Context(), "session")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tools[0].Execute(t.Context(), json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-events:
		if len(event.Message) < 2*1024*1024 || event.InstanceID != "browser" || event.Channel != "browser" {
			t.Fatal("large event or source lost")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("notification not delivered")
	}
	if err := r.publishStream(json.RawMessage(`{"owner":"other","registrationId":"unknown","message":{}}`)); err == nil {
		t.Fatal("forged stream accepted")
	}
	if _, err := r.Apply(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.Request(t.Context(), "browser", "browser", json.RawMessage(`{}`)); err == nil {
		t.Fatal("plugin stop retained a stream")
	}
}
