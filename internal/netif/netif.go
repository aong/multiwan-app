package netif

import (
	"context"
	"net"
	"sort"
	"strings"
	"time"
)

// Adapter represents a detected IPv4 network interface on the host.
type Adapter struct {
	Name      string `json:"name"`
	IP        string `json:"ip"`
	MAC       string `json:"mac"`
	SSID      string `json:"ssid"`
	Band      string `json:"band"`
	Signal    string `json:"signal"`
	IsVirtual bool   `json:"isVirtual"`
	Up        bool   `json:"up"`
}

var virtualKeywords = []string{
	"vethernet", "wsl", "hyper-v", "vmware", "virtualbox",
	"vbox", "docker", "tailscale", "wireguard", "zerotier",
	"loopback", "teredo", "isatap", "bluetooth", "vpn", "tap-", "tun",
}

func isVirtualName(name string) bool {
	lower := strings.ToLower(name)
	for _, kw := range virtualKeywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// Discover returns all active IPv4 interfaces including WLAN SSID metadata (calls netsh).
func Discover() ([]Adapter, error) {
	return discoverInternal(true)
}

// DiscoverIPsOnly returns all active IPv4 interfaces without invoking netsh wlan
// (prevents Windows 11 Location tray icon flicker during background polling).
func DiscoverIPsOnly() ([]Adapter, error) {
	return discoverInternal(false)
}

func discoverInternal(includeWLAN bool) ([]Adapter, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}

	var wlanMap map[string]wlanInfo
	if includeWLAN {
		wlanMap = discoverWLAN()
	}

	var result []Adapter
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil {
				continue
			}
			// Skip APIPA / link-local
			if ip4[0] == 169 && ip4[1] == 254 {
				continue
			}
			var wi wlanInfo
			if wlanMap != nil {
				wi = wlanMap[iface.Name]
			}
			result = append(result, Adapter{
				Name:      iface.Name,
				IP:        ip4.String(),
				MAC:       iface.HardwareAddr.String(),
				SSID:      wi.SSID,
				Band:      wi.Band,
				Signal:    wi.Signal,
				IsVirtual: isVirtualName(iface.Name),
				Up:        true,
			})
			break // one primary IPv4 per interface
		}
	}

	sort.Slice(result, func(i, j int) bool {
		if result[i].IsVirtual != result[j].IsVirtual {
			return !result[i].IsVirtual
		}
		return result[i].Name < result[j].Name
	})

	return result, nil
}

// ProbeLatency tests outbound connectivity from a specific local IPv4 address
// by establishing a TCP connection to reliable public endpoints.
func ProbeLatency(ctx context.Context, localIP string, timeout time.Duration) (int64, error) {
	targets := []string{"1.1.1.1:443", "8.8.8.8:443"}
	ip := net.ParseIP(localIP)
	if ip == nil {
		return -1, &net.AddrError{Err: "invalid local IP", Addr: localIP}
	}

	var lastErr error
	for _, target := range targets {
		dialer := &net.Dialer{
			Timeout:   timeout,
			LocalAddr: &net.TCPAddr{IP: ip, Port: 0},
		}
		start := time.Now()
		conn, err := dialer.DialContext(ctx, "tcp4", target)
		if err == nil {
			rtt := time.Since(start).Milliseconds()
			_ = conn.Close()
			if rtt < 1 {
				rtt = 1
			}
			return rtt, nil
		}
		lastErr = err
	}
	return -1, lastErr
}
