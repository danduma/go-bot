package hostruntime

import "testing"

func TestReaderThatLosesHostEventsIsDisconnected(t *testing.T) {
	host := &NativeHost{}
	slow, stopSlow := host.SubscribeHostEvents()
	quick, stopQuick := host.SubscribeHostEvents()
	defer stopQuick()
	for n := range 65 {
		host.PublishHostEvent("apps.changed", n)
		if event := <-quick; event.Data != n {
			t.Fatalf("event %d: %+v", n, event)
		}
	}
	for n := range 64 {
		if event, ok := <-slow; !ok || event.Data != n {
			t.Fatalf("event %d: %+v %v", n, event, ok)
		}
	}
	select {
	case event, ok := <-slow:
		if ok {
			t.Fatalf("event after a lost one: %+v", event)
		}
	default:
		t.Fatal("the reader was not told that it missed an event")
	}
	stopSlow()
	host.PublishHostEvent("apps.changed", 65)
	if event, ok := <-quick; !ok || event.Data != 65 {
		t.Fatalf("%+v %v", event, ok)
	}
}
