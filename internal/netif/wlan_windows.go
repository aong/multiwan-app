//go:build windows

package netif

import (
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

type wlanInfo struct {
	SSID   string
	Band   string
	Signal string
	BSSID  string
}

type NearbyNetwork struct {
	SSID         string   `json:"ssid"`
	BSSID        string   `json:"bssid"`
	Band         string   `json:"band"`
	Channel      int      `json:"channel"`
	Signal       int      `json:"signal"`
	Connected    bool     `json:"connected"`
	Conflict     bool     `json:"conflict"`
	ConflictWith []string `json:"conflictWith,omitempty"`
}

// discoverWLAN parses `netsh wlan show interfaces` to map interface Name -> SSID/Band/Signal/BSSID.
func discoverWLAN() map[string]wlanInfo {
	outMap := make(map[string]wlanInfo)
	cmd := exec.Command("netsh", "wlan", "show", "interfaces")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return outMap
	}

	var curName string
	var cur wlanInfo
	flush := func() {
		if curName != "" {
			outMap[curName] = cur
		}
	}

	lines := strings.Split(string(out), "\n")
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		colonIdx := strings.Index(line, ":")
		if colonIdx < 0 {
			continue
		}
		key := strings.TrimSpace(line[:colonIdx])
		val := strings.TrimSpace(line[colonIdx+1:])

		switch key {
		case "Name":
			flush()
			curName = val
			cur = wlanInfo{}
		case "SSID":
			cur.SSID = val
		case "AP BSSID", "BSSID":
			cur.BSSID = strings.ToLower(val)
		case "Band":
			cur.Band = val
		case "Signal":
			cur.Signal = val
		}
	}
	flush()
	return outMap
}

func channelBlock5G(ch int) int {
	switch {
	case ch >= 36 && ch <= 48:
		return 36
	case ch >= 52 && ch <= 64:
		return 52
	case ch >= 100 && ch <= 112:
		return 100
	case ch >= 116 && ch <= 128:
		return 116
	case ch >= 132 && ch <= 144:
		return 132
	case ch >= 149 && ch <= 161:
		return 149
	case ch == 165:
		return 165
	default:
		return ch
	}
}

func parseMAC6(s string) ([6]byte, bool) {
	var out [6]byte
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 6 {
		return out, false
	}
	for i, p := range parts {
		v, err := strconv.ParseUint(p, 16, 8)
		if err != nil {
			return out, false
		}
		out[i] = byte(v)
	}
	return out, true
}

func absByteDiff(a, b byte) int {
	if a >= b {
		return int(a - b)
	}
	return int(b - a)
}

// isSameRouterVirtualAP returns true when two BSSIDs on the exact same channel
// are virtual interfaces (e.g., Mesh backhaul / Hidden SSID) emitted by the same physical AP radio.
func isSameRouterVirtualAP(a, b NearbyNetwork) bool {
	if a.Channel != b.Channel {
		return false
	}
	macA, okA := parseMAC6(a.BSSID)
	macB, okB := parseMAC6(b.BSSID)
	if !okA || !okB {
		return false
	}
	// Same OUI when ignoring the Locally Administered bit (0x02) on octet 0
	if (macA[0]&^0x02) != (macB[0]&^0x02) || macA[1] != macB[1] || macA[2] != macB[2] {
		return false
	}
	laDiff := (macA[0] & 0x02) != (macB[0] & 0x02)
	hasHidden := a.SSID == "" || b.SSID == ""
	if !laDiff && !hasHidden {
		return false
	}
	// Common multi-BSSID patterns:
	// 1) Octet 3 incremented (e.g. c0:fd:84:e2:24:5c vs c2:fd:84:e3:24:5c)
	if absByteDiff(macA[3], macB[3]) <= 1 && macA[4] == macB[4] && macA[5] == macB[5] {
		return true
	}
	// 2) Sequential last octet on same radio (e.g. xx:xx:xx:aa:bb:5c vs xx:xx:xx:aa:bb:5d)
	if macA[3] == macB[3] && macA[4] == macB[4] && absByteDiff(macA[5], macB[5]) <= 7 {
		return true
	}
	return false
}

func channelsConflict(a, b NearbyNetwork) bool {
	if a.Band != b.Band || a.Channel <= 0 || b.Channel <= 0 {
		return false
	}
	// Ignore very weak distant neighbor APs (< 45%)
	if a.Signal < 45 || b.Signal < 45 {
		return false
	}
	// Ignore Virtual/Hidden BSSIDs emitted by the same physical router radio
	if isSameRouterVirtualAP(a, b) {
		return false
	}
	if strings.Contains(a.Band, "2.4") {
		diff := a.Channel - b.Channel
		if diff < 0 {
			diff = -diff
		}
		return diff <= 3
	}
	// 5 GHz: same 80 MHz block or exact channel
	return channelBlock5G(a.Channel) == channelBlock5G(b.Channel)
}

func displayNetName(n NearbyNetwork) string {
	if n.SSID != "" {
		return n.SSID
	}
	if n.BSSID != "" {
		return "(Hidden) [" + n.BSSID + "]"
	}
	return "(Hidden)"
}

func AnnotateConflicts(nets []NearbyNetwork) []NearbyNetwork {
	for i := range nets {
		nets[i].Conflict = false
		nets[i].ConflictWith = nil
	}
	for i := 0; i < len(nets); i++ {
		for j := i + 1; j < len(nets); j++ {
			if channelsConflict(nets[i], nets[j]) {
				nets[i].Conflict = true
				nets[j].Conflict = true
				nets[i].ConflictWith = append(nets[i].ConflictWith, displayNetName(nets[j]))
				nets[j].ConflictWith = append(nets[j].ConflictWith, displayNetName(nets[i]))
			}
		}
	}
	return nets
}

// ScanNearbyWiFi scans visible Wi-Fi networks & channels using netsh wlan show networks mode=bssid.
func ScanNearbyWiFi() ([]NearbyNetwork, error) {
	connectedBSSIDs := make(map[string]bool)
	for _, info := range discoverWLAN() {
		if info.BSSID != "" {
			connectedBSSIDs[info.BSSID] = true
		}
	}

	cmd := exec.Command("netsh", "wlan", "show", "networks", "mode=bssid")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	byBSSID := make(map[string]NearbyNetwork)
	var curSSID string
	var curBSSID string
	var curNet NearbyNetwork

	flushBSSID := func() {
		if curBSSID == "" || curNet.Channel == 0 {
			return
		}
		curNet.SSID = curSSID
		curNet.BSSID = curBSSID
		curNet.Connected = connectedBSSIDs[curBSSID]
		if existing, ok := byBSSID[curBSSID]; !ok || curNet.Signal > existing.Signal {
			byBSSID[curBSSID] = curNet
		}
	}

	lines := strings.Split(string(out), "\n")
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		colonIdx := strings.Index(line, ":")
		if colonIdx < 0 {
			continue
		}
		key := strings.TrimSpace(line[:colonIdx])
		val := strings.TrimSpace(line[colonIdx+1:])

		switch {
		case strings.HasPrefix(key, "SSID "):
			flushBSSID()
			curSSID = val
			curBSSID = ""
			curNet = NearbyNetwork{}
		case strings.HasPrefix(key, "BSSID "):
			flushBSSID()
			curBSSID = strings.ToLower(val)
			curNet = NearbyNetwork{}
		case key == "Signal":
			s := strings.TrimSuffix(strings.TrimSpace(val), "%")
			if n, e := strconv.Atoi(s); e == nil {
				curNet.Signal = n
			}
		case key == "Band":
			curNet.Band = val
		case key == "Channel":
			if n, e := strconv.Atoi(strings.TrimSpace(val)); e == nil {
				curNet.Channel = n
			}
		}
	}
	flushBSSID()

	result := make([]NearbyNetwork, 0, len(byBSSID))
	for _, n := range byBSSID {
		if n.Band == "" {
			if n.Channel <= 14 {
				n.Band = "2.4 GHz"
			} else {
				n.Band = "5 GHz"
			}
		}
		result = append(result, n)
	}

	sort.Slice(result, func(i, j int) bool {
		if result[i].Band != result[j].Band {
			return result[i].Band > result[j].Band // 5 GHz first
		}
		if result[i].Channel != result[j].Channel {
			return result[i].Channel < result[j].Channel
		}
		return result[i].Signal > result[j].Signal
	})

	return AnnotateConflicts(result), nil
}
