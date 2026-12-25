package host

import (
	"kami/internal/apps"
	"kami/internal/hostruntime"
)

// announceApps puts every saved App change on the Host stream, whoever made it.
func announceApps(store *apps.Store, host *hostruntime.NativeHost) {
	store.OnChange(func(change apps.Change) { host.PublishHostEvent("apps.changed", change) })
}
