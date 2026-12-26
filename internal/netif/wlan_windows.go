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

func channelsConflict(a, b NearbyNetwork) bool {
	if a.Band != b.Band || a.Channel <= 0 || b.Channel <= 0 {
		return false
	}
	// Ignore very weak distant neighbor APs (< 45%)
	if a.Signal < 45 || b.Signal < 45 {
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
				nameJ := nets[j].SSID
				if nameJ == "" {
					nameJ = "(Hidden)"
				}
				nameI := nets[i].SSID
				if nameI == "" {
					nameI = "(Hidden)"
				}
				nets[i].ConflictWith = append(nets[i].ConflictWith, nameJ)
				nets[j].ConflictWith = append(nets[j].ConflictWith, nameI)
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
