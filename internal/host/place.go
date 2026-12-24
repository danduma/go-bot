package host

import (
	sessionformat "kami/harness/session"
	"kami/internal/accountsettings"
	"kami/internal/channels"
	"kami/internal/connectors"
	"kami/internal/hostruntime"
)

// place is where a Host keeps its data and listens. The image fixes it.
type place struct {
	data        string
	agentsHome  string // skills from outside Kami
	searchIndex string // rebuilt when missing, so it is not part of the data
	listen      string
}

// driven is what the simulator needs of a running Host. The ordinary build
// takes it and does nothing with it.
type driven struct {
	root        string
	native      *hostruntime.NativeHost
	models      *hostModels
	account     *accountsettings.Store
	background  *backgroundService
	connectors  *connectors.Service
	channels    *channels.Service
	engines     *channelHosts
	atWorkspace func(string) sessionformat.FileStore
}
