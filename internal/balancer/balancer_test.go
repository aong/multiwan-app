package balancer

import "testing"

func TestWeightedPickAndFailover(t *testing.T) {
	b := &Balancer{
		mode: ModeBalance,
		ifaces: map[string]*managedIf{
			"Wi-Fi":   {name: "Wi-Fi", ip: "192.168.1.10", enabled: true, healthy: true, weight: 3},
			"Wi-Fi 2": {name: "Wi-Fi 2", ip: "192.168.2.10", enabled: true, healthy: true, weight: 1},
		},
		order:  []string{"Wi-Fi", "Wi-Fi 2"},
		stopCh: make(chan struct{}),
	}

	counts := map[string]int{}
	for i := 0; i < 40; i++ {
		cands := b.pickCandidates()
		if len(cands) != 2 {
			t.Fatalf("expected 2 candidates, got %d", len(cands))
		}
		counts[cands[0].name]++
	}
	if counts["Wi-Fi"] != 30 || counts["Wi-Fi 2"] != 10 {
		t.Fatalf("unexpected weighted distribution: %+v", counts)
	}

	// Simulate Wi-Fi going down -> must fail over 100% to Wi-Fi 2
	b.ifaces["Wi-Fi"].healthy = false
	for i := 0; i < 10; i++ {
		cands := b.pickCandidates()
		if cands[0].name != "Wi-Fi 2" {
			t.Fatalf("expected failover to Wi-Fi 2, got %s", cands[0].name)
		}
	}

	// Switch to Failover mode with both healthy -> highest weight always wins
	b.ifaces["Wi-Fi"].healthy = true
	if err := b.SetMode(ModeFailover); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		cands := b.pickCandidates()
		if cands[0].name != "Wi-Fi" {
			t.Fatalf("expected primary Wi-Fi in failover mode, got %s", cands[0].name)
		}
	}
}

func TestSmartStickyPerDomainAndFailover(t *testing.T) {
	b := &Balancer{
		mode: ModeSmart,
		ifaces: map[string]*managedIf{
			"Wi-Fi":   {name: "Wi-Fi", ip: "192.168.1.10", enabled: true, healthy: true, weight: 5},
			"Wi-Fi 2": {name: "Wi-Fi 2", ip: "192.168.2.10", enabled: true, healthy: true, weight: 5},
		},
		order:  []string{"Wi-Fi", "Wi-Fi 2"},
		sticky: make(map[string]stickyEntry),
		stopCh: make(chan struct{}),
	}

	// All subdomains of claude.ai must pin to the exact same interface
	first := b.pickCandidatesForHost("claude.ai:443", "")[0].name
	for i := 0; i < 15; i++ {
		got := b.pickCandidatesForHost("api.claude.ai:443", "")[0].name
		if got != first {
			t.Fatalf("expected sticky interface %s for api.claude.ai, got %s", first, got)
		}
	}

	// A different domain should balance to the other interface
	second := b.pickCandidatesForHost("youtube.com:443", "")[0].name
	if second == first {
		t.Fatalf("expected youtube.com to balance to other interface, both got %s", first)
	}

	// If pinned interface goes down, claude.ai must immediately fail over
	b.ifaces[first].healthy = false
	failover := b.pickCandidatesForHost("claude.ai:443", "")[0].name
	if failover == first {
		t.Fatalf("expected failover away from unhealthy %s", first)
	}
}
