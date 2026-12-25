package hostruntime

// HostEvent carries changes that do not belong to one chat, such as an installed
// CLI's models. It uses the same HTTP stream and subscriber lifetime as chat events.
type HostEvent struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

func (h *NativeHost) PublishHostEvent(kind string, data any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for reader := range h.hostEvents {
		select {
		case reader <- HostEvent{Type: kind, Data: data}:
		default:
			// A slow client must not delay an updater. Its stream ends after the events
			// it still holds, because clients read their state again when they reconnect.
			delete(h.hostEvents, reader)
			close(reader)
		}
	}
}

// SubscribeHostEvents closes the channel of a reader that falls too far behind.
func (h *NativeHost) SubscribeHostEvents() (<-chan HostEvent, func()) {
	reader := make(chan HostEvent, 64)
	h.mu.Lock()
	if h.hostEvents == nil {
		h.hostEvents = map[chan HostEvent]struct{}{}
	}
	h.hostEvents[reader] = struct{}{}
	h.mu.Unlock()
	return reader, func() { h.mu.Lock(); delete(h.hostEvents, reader); h.mu.Unlock() }
}
