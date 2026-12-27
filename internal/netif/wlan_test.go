//go:build windows

package netif

import "testing"

func TestAnnotateConflicts(t *testing.T) {
	nets := []NearbyNetwork{
		{SSID: "Aong_Redmi_5G", Band: "5 GHz", Channel: 36, Signal: 95},
		{SSID: "Redmi_Hotspot", Band: "5 GHz", Channel: 48, Signal: 90}, // conflicts with 36 (same 80MHz block 36-48)
		{SSID: "AongTrue5G", Band: "5 GHz", Channel: 165, Signal: 85},   // clean standalone 20MHz
		{SSID: "Aong_24G", Band: "2.4 GHz", Channel: 1, Signal: 90},
		{SSID: "True_24G", Band: "2.4 GHz", Channel: 6, Signal: 85},     // clean (diff=5 > 3)
		{SSID: "Overlap_24G", Band: "2.4 GHz", Channel: 8, Signal: 80},  // conflicts with 6 (diff=2 <= 3)
	}
	res := AnnotateConflicts(nets)
	if !res[0].Conflict || !res[1].Conflict {
		t.Fatalf("expected 5GHz ch36 and ch48 to conflict")
	}
	if res[2].Conflict {
		t.Fatalf("expected 5GHz ch165 NOT to conflict")
	}
	if res[3].Conflict {
		t.Fatalf("expected 2.4GHz ch1 NOT to conflict")
	}
	if !res[4].Conflict || !res[5].Conflict {
		t.Fatalf("expected 2.4GHz ch6 and ch8 to conflict")
	}
}

func TestSameRouterVirtualAPNotConflict(t *testing.T) {
	nets := []NearbyNetwork{
		{SSID: "Aong 5G", BSSID: "c0:fd:84:e2:24:5c", Band: "5 GHz", Channel: 149, Signal: 60},
		{SSID: "", BSSID: "c2:fd:84:e3:24:5c", Band: "5 GHz", Channel: 149, Signal: 80},
		// Separate physical router on same channel must still conflict
		{SSID: "Redmi_2.4G", BSSID: "28:d1:27:18:03:7e", Band: "2.4 GHz", Channel: 1, Signal: 93},
		{SSID: "Redmi_2.4G_plus", BSSID: "58:ea:1f:40:43:0a", Band: "2.4 GHz", Channel: 1, Signal: 78},
	}
	res := AnnotateConflicts(nets)
	if res[0].Conflict || res[1].Conflict {
		t.Fatalf("expected same-router virtual/hidden BSSID NOT to conflict, got %+v / %+v", res[0], res[1])
	}
	if !res[2].Conflict || !res[3].Conflict {
		t.Fatalf("expected different physical routers on ch1 to conflict")
	}
}
