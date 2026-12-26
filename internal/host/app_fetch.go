package host

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"time"

	"kami/internal/accountsettings"
	"kami/internal/approvals"
	"kami/internal/apps"
)

// appNetwork describes what surrounds the Host, which no app may reach.
type appNetwork struct {
	hosts      []netip.Addr
	containers []netip.Prefix
}

// containerNetwork is for a Host in its container. Its interfaces are then on the
// container network, and host.docker.internal is the computer that runs it.
func containerNetwork(ctx context.Context) appNetwork {
	addresses, _ := net.InterfaceAddrs()
	network := appNetwork{containers: containerPrefixes(addresses)}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	network.hosts, _ = net.DefaultResolver.LookupNetIP(ctx, "ip", "host.docker.internal") // Not every runtime has it.
	return network
}

func containerPrefixes(addresses []net.Addr) []netip.Prefix {
	var out []netip.Prefix
	for _, address := range addresses {
		if prefix, err := netip.ParsePrefix(address.String()); err == nil && !prefix.Addr().IsLoopback() {
			out = append(out, prefix.Masked())
		}
	}
	return out
}

// marketApp decides whose code an app is, from what the Host saved when it was
// installed. fetch, ask and jobs all have to use it, and never a claim of the page.
func marketApp(ctx context.Context, store *apps.Store, account *accountsettings.Store, id string) (bool, error) {
	if _, err := store.Get(ctx, id); err != nil {
		return false, err
	}
	if installedEarlier(account, id) {
		return true, nil
	}
	return store.FromMarket(ctx, id)
}

// installedEarlier knows the apps from the market that were installed before the store
// kept this. They are only in the account settings.
func installedEarlier(account *accountsettings.Store, id string) bool {
	for _, installed := range account.Snapshot().Apps {
		if installed.AppID == id {
			return true
		}
	}
	return false
}

// appMay reports whether an app may do something now. The owner's own apps may, and one
// from the market needs a grant.
func appMay(ctx context.Context, store *apps.Store, account *accountsettings.Store, id string, granted func(apps.Grants) bool) (bool, error) {
	market, err := marketApp(ctx, store, account, id)
	if err != nil || !market {
		return err == nil, err
	}
	grants, err := store.Grants(ctx, id)
	return err == nil && granted(grants), err
}

// newAppFetch builds the service behind kami.fetch, for pages and jobs. It registers
// its approvals, so call it before the approval desk starts.
func newAppFetch(store *apps.Store, account *accountsettings.Store, desk *approvals.Service, origin func() approvals.Origin, network appNetwork) *apps.FetchService {
	return apps.NewFetchService(apps.FetchOptions{
		App: func(ctx context.Context, id string) (apps.FetchApp, error) {
			app := apps.FetchApp{Origin: origin()}
			var err error
			app.Market, err = marketApp(ctx, store, account, id)
			if err == nil && app.Market { // The owner's own apps are not limited to a list.
				if app.Addresses, err = store.NetworkAddresses(ctx, id); err != nil {
					return app, err
				}
				var grants apps.Grants
				grants, err = store.Grants(ctx, id)
				app.GrantedOrigins = grants.NetworkOrigins
			}
			return app, err
		},
		Key:               store.FetchKey,
		ChangesAllowed:    store.ChangesAllowed,
		HostIPs:           network.hosts,
		ContainerNetworks: network.containers,
		Approvals:         desk,
	})
}

// withAppFetch adds the fetch route to the other routes of apps.
func withAppFetch(fetch *apps.FetchService, others http.Handler) http.Handler {
	routes := fetch.Handler()
	mux := http.NewServeMux()
	mux.Handle("POST /v1/apps/{id}/fetch", routes)
	mux.Handle("/", others)
	return mux
}
