package apps

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"path"
	"strings"

	"kami/internal/publicnet"
)

func (s *FetchService) checkIP(app FetchApp, address netip.Addr) error {
	address = address.Unmap().WithZone("")
	// A listed name of a market app can point into the home network. Only the
	// owner's own apps may go there.
	if app.Market && !publicnet.IsPublicIP(address) {
		return ErrFetchAddress
	}
	if !address.IsValid() || address.IsLoopback() || address.IsUnspecified() || address.IsMulticast() {
		return ErrFetchAddress
	}
	// Metadata and workload-credential endpoints are not home devices. Keep
	// this separate from link-local ranges, which also contain real LAN devices.
	switch address.String() {
	case "169.254.169.254", "169.254.170.2", "169.254.170.23", "169.254.0.23", "169.254.42.42", "100.100.100.200", "fd00:ec2::254", "fd00:ec2::23":
		return ErrFetchAddress
	}
	for _, host := range s.hostIPs {
		if address == host.Unmap().WithZone("") {
			return ErrFetchAddress
		}
	}
	for _, host := range s.options.HostIPs {
		if address == host.Unmap().WithZone("") {
			return ErrFetchAddress
		}
	}
	for _, network := range s.options.ContainerNetworks {
		if network.Contains(address) {
			return ErrFetchAddress
		}
	}
	return nil
}

func (s *FetchService) checkURL(app FetchApp, u *url.URL) error {
	if address, err := netip.ParseAddr(u.Hostname()); err == nil {
		if err := s.checkIP(app, address); err != nil {
			return err
		}
	}
	if !app.Market {
		return nil
	}
	for _, raw := range app.Addresses {
		allowed, err := fetchURL(raw)
		if err != nil || fetchOrigin(allowed) != fetchOrigin(u) {
			continue
		}
		base := path.Clean("/" + strings.TrimPrefix(allowed.Path, "/"))
		target := path.Clean("/" + strings.TrimPrefix(u.Path, "/"))
		if base == "/" || target == base || strings.HasPrefix(target, base+"/") {
			return nil
		}
	}
	return ErrFetchAddress
}

// DNS is resolved here, at the socket boundary. Dial receives a numeric address,
// so a second DNS answer cannot change the destination after it was checked.
// A fresh transport connection for every request also rechecks redirect hops.
func (s *FetchService) dial(ctx context.Context, app FetchApp, network, target string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(target)
	if err != nil {
		return nil, err
	}
	addresses := []netip.Addr{}
	if address, err := netip.ParseAddr(host); err == nil {
		addresses = append(addresses, address)
	} else {
		addresses, err = s.lookupIP(ctx, host)
		if err != nil {
			return nil, err
		}
	}
	if len(addresses) == 0 {
		return nil, ErrFetchAddress
	}
	for _, address := range addresses {
		if err := s.checkIP(app, address); err != nil {
			return nil, err
		}
	}
	for _, address := range addresses {
		var conn net.Conn
		conn, err = s.dialContext(ctx, network, net.JoinHostPort(address.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, err
}
