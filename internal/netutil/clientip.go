// Package netutil holds small HTTP networking helpers shared by the API and the agent gateway.
package netutil

import (
	"net"
	"net/http"
	"strings"
)

// Proxies are the reverse proxies whose forwarding headers are trusted.
type Proxies []*net.IPNet

// ParseProxies parses CIDRs or single IPs; invalid entries are skipped.
func ParseProxies(list []string) Proxies {
	var out Proxies
	for _, cidr := range list {
		cidr = strings.TrimSpace(cidr)
		if _, n, err := net.ParseCIDR(cidr); err == nil {
			out = append(out, n)
		} else if ip := net.ParseIP(cidr); ip != nil {
			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			out = append(out, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
		}
	}
	return out
}

// Trusts reports whether ip is a trusted proxy.
func (p Proxies) Trusts(ip net.IP) bool {
	if ip == nil {
		return false
	}
	for _, n := range p {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// RemoteIP is the address of the direct peer (the proxy, when there is one).
func RemoteIP(r *http.Request) net.IP {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return net.ParseIP(host)
}

// ClientIP is the client's address. Forwarding headers are only read when the direct peer is
// a trusted proxy; X-Forwarded-For is walked from the right, skipping trusted proxies.
func (p Proxies) ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if !p.Trusts(RemoteIP(r)) {
		return host
	}
	xff := r.Header.Get("X-Forwarded-For")
	if xff == "" {
		if xr := r.Header.Get("X-Real-IP"); xr != "" {
			return strings.TrimSpace(xr)
		}
		return host
	}
	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		cand := strings.TrimSpace(parts[i])
		pip := net.ParseIP(cand)
		if pip == nil {
			continue
		}
		if !p.Trusts(pip) {
			return cand
		}
	}
	return strings.TrimSpace(parts[0])
}
