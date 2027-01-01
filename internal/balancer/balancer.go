package balancer

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"multiwan/internal/config"
	"multiwan/internal/netif"
)

type Mode string

const (
	ModeSmart    Mode = "smart"
	ModeBalance  Mode = "balance"
	ModeFailover Mode = "failover"
)

type stickyEntry struct {
	ifaceName string
	expiresAt time.Time
}

type InterfaceState struct {
	Name        string `json:"name"`
	IP          string `json:"ip"`
	MAC         string `json:"mac"`
	SSID        string `json:"ssid"`
	Band        string `json:"band"`
	Signal      string `json:"signal"`
	IsVirtual   bool   `json:"isVirtual"`
	Enabled     bool   `json:"enabled"`
	Healthy     bool   `json:"healthy"`
	Weight      int    `json:"weight"`
	LatencyMs   int64  `json:"latencyMs"`
	LastError   string `json:"lastError"`
	ActiveConns int64  `json:"activeConns"`
	TotalTx     uint64 `json:"totalTx"`
	TotalRx     uint64 `json:"totalRx"`
	TxBps       uint64 `json:"txBps"`
	RxBps       uint64 `json:"rxBps"`
	TotalConns  uint64 `json:"totalConns"`
}

type managedIf struct {
	mu          sync.RWMutex
	name        string
	ip          string
	mac         string
	ssid        string
	band        string
	signal      string
	isVirtual   bool
	enabled     bool
	healthy     bool
	weight      int
	latencyMs   int64
	lastError   string
	failCount   int
	activeConns int64
	totalTx     uint64
	totalRx     uint64
	totalConns  uint64

	prevTx uint64
	prevRx uint64
	txBps  uint64
	rxBps  uint64
}

type Balancer struct {
	mu       sync.RWMutex
	mode     Mode
	ifaces   map[string]*managedIf
	order    []string
	saved    map[string]config.InterfacePref
	rrCursor uint64
	stickyMu sync.RWMutex
	sticky   map[string]stickyEntry
	stopCh   chan struct{}
	wg       sync.WaitGroup
}

func NewWithConfig(cfg config.AppConfig) *Balancer {
	m := Mode(cfg.Mode)
	if m != ModeSmart && m != ModeBalance && m != ModeFailover {
		m = ModeSmart
	}
	savedCopy := make(map[string]config.InterfacePref, len(cfg.Interfaces))
	for k, v := range cfg.Interfaces {
		savedCopy[k] = v
	}
	b := &Balancer{
		mode:   m,
		ifaces: make(map[string]*managedIf),
		saved:  savedCopy,
		sticky: make(map[string]stickyEntry),
		stopCh: make(chan struct{}),
	}
	_ = b.RefreshInterfaces()
	return b
}

func New() *Balancer {
	return NewWithConfig(config.AppConfig{Mode: string(ModeSmart)})
}

func (b *Balancer) Start() {
	b.wg.Add(2)
	go b.healthLoop()
	go b.rateLoop()
}

func (b *Balancer) Stop() {
	close(b.stopCh)
	b.wg.Wait()
}

func (b *Balancer) SetMode(m Mode) error {
	if m != ModeSmart && m != ModeBalance && m != ModeFailover {
		return fmt.Errorf("unsupported mode: %s", m)
	}
	b.mu.Lock()
	b.mode = m
	b.mu.Unlock()
	return nil
}

func (b *Balancer) GetMode() Mode {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.mode
}

func (b *Balancer) UpdateInterface(name string, enabled *bool, weight *int) error {
	b.mu.RLock()
	m, ok := b.ifaces[name]
	b.mu.RUnlock()
	if !ok {
		return fmt.Errorf("interface not found: %s", name)
	}
	m.mu.Lock()
	if enabled != nil {
		m.enabled = *enabled
	}
	if weight != nil {
		w := *weight
		if w < 1 {
			w = 1
		}
		if w > 10 {
			w = 10
		}
		m.weight = w
	}
	pref := config.InterfacePref{Enabled: m.enabled, Weight: m.weight}
	m.mu.Unlock()

	b.mu.Lock()
	if b.saved == nil {
		b.saved = make(map[string]config.InterfacePref)
	}
	b.saved[name] = pref
	b.mu.Unlock()
	return nil
}

func (b *Balancer) RefreshInterfaces() error {
	if err := b.syncAdapters(true); err != nil {
		return err
	}
	b.RunHealthCheckNow()
	return nil
}

// syncAdapters refreshes active IPv4 adapters without resetting traffic counters.
// When includeWLAN is false, it skips calling netsh unless an adapter was added or its IP changed.
func (b *Balancer) syncAdapters(includeWLAN bool) error {
	var adapters []netif.Adapter
	var err error
	if includeWLAN {
		adapters, err = netif.Discover()
	} else {
		adapters, err = netif.DiscoverIPsOnly()
	}
	if err != nil {
		return err
	}

	needWLANRefresh := false
	b.mu.Lock()
	seen := make(map[string]bool, len(adapters))
	var newOrder []string
	for _, a := range adapters {
		seen[a.Name] = true
		newOrder = append(newOrder, a.Name)
		if existing, ok := b.ifaces[a.Name]; ok {
			existing.mu.Lock()
			if existing.ip != a.IP {
				existing.failCount = 0
				existing.lastError = ""
				if !includeWLAN {
					needWLANRefresh = true
				}
			}
			existing.ip = a.IP
			existing.mac = a.MAC
			if includeWLAN {
				existing.ssid = a.SSID
				existing.band = a.Band
				existing.signal = a.Signal
			}
			existing.isVirtual = a.IsVirtual
			existing.mu.Unlock()
		} else {
			if !includeWLAN && !a.IsVirtual {
				needWLANRefresh = true
			}
			enabled := !a.IsVirtual
			weight := 5
			if pref, hasPref := b.saved[a.Name]; hasPref {
				enabled = pref.Enabled
				if pref.Weight >= 1 && pref.Weight <= 10 {
					weight = pref.Weight
				}
			}
			b.ifaces[a.Name] = &managedIf{
				name:      a.Name,
				ip:        a.IP,
				mac:       a.MAC,
				ssid:      a.SSID,
				band:      a.Band,
				signal:    a.Signal,
				isVirtual: a.IsVirtual,
				enabled:   enabled,
				healthy:   true,
				weight:    weight,
				latencyMs: -1,
			}
		}
	}
	for name := range b.ifaces {
		if !seen[name] {
			delete(b.ifaces, name)
		}
	}
	b.order = newOrder
	b.mu.Unlock()

	// Only call netsh once when a physical adapter was added or actually changed IP
	if needWLANRefresh {
		return b.syncAdapters(true)
	}
	return nil
}

func (b *Balancer) RunHealthCheckNow() {
	b.mu.RLock()
	list := make([]*managedIf, 0, len(b.order))
	for _, name := range b.order {
		if m, ok := b.ifaces[name]; ok {
			list = append(list, m)
		}
	}
	b.mu.RUnlock()

	var wg sync.WaitGroup
	for _, m := range list {
		wg.Add(1)
		go func(mi *managedIf) {
			defer wg.Done()
			mi.mu.RLock()
			ip := mi.ip
			mi.mu.RUnlock()

			ctx, cancel := context.WithTimeout(context.Background(), 4000*time.Millisecond)
			defer cancel()
			rtt, err := netif.ProbeLatency(ctx, ip, 4000*time.Millisecond)

			mi.mu.Lock()
			if err != nil {
				mi.failCount++
				mi.lastError = err.Error()
				// Require 2 consecutive failures before flipping ONLINE -> OFFLINE
				// to prevent false offline blips on mobile hotspots waking from idle.
				if mi.failCount >= 2 || mi.latencyMs < 0 {
					mi.healthy = false
					mi.latencyMs = -1
				}
			} else {
				mi.failCount = 0
				mi.healthy = true
				mi.latencyMs = rtt
				mi.lastError = ""
			}
			mi.mu.Unlock()
		}(m)
	}
	wg.Wait()
}

func (b *Balancer) healthLoop() {
	defer b.wg.Done()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-b.stopCh:
			return
		case <-ticker.C:
			_ = b.syncAdapters(false)
			b.RunHealthCheckNow()
		}
	}
}

func (b *Balancer) rateLoop() {
	defer b.wg.Done()
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-b.stopCh:
			return
		case <-ticker.C:
			b.mu.RLock()
			for _, m := range b.ifaces {
				tx := atomic.LoadUint64(&m.totalTx)
				rx := atomic.LoadUint64(&m.totalRx)
				m.mu.Lock()
				if tx >= m.prevTx {
					m.txBps = tx - m.prevTx
				}
				if rx >= m.prevRx {
					m.rxBps = rx - m.prevRx
				}
				m.prevTx = tx
				m.prevRx = rx
				m.mu.Unlock()
			}
			b.mu.RUnlock()
		}
	}
}

func (b *Balancer) Snapshot() []InterfaceState {
	b.mu.RLock()
	defer b.mu.RUnlock()

	out := make([]InterfaceState, 0, len(b.order))
	for _, name := range b.order {
		m, ok := b.ifaces[name]
		if !ok {
			continue
		}
		m.mu.RLock()
		out = append(out, InterfaceState{
			Name:        m.name,
			IP:          m.ip,
			MAC:         m.mac,
			SSID:        m.ssid,
			Band:        m.band,
			Signal:      m.signal,
			IsVirtual:   m.isVirtual,
			Enabled:     m.enabled,
			Healthy:     m.healthy,
			Weight:      m.weight,
			LatencyMs:   m.latencyMs,
			LastError:   m.lastError,
			ActiveConns: atomic.LoadInt64(&m.activeConns),
			TotalTx:     atomic.LoadUint64(&m.totalTx),
			TotalRx:     atomic.LoadUint64(&m.totalRx),
			TxBps:       m.txBps,
			RxBps:       m.rxBps,
			TotalConns:  atomic.LoadUint64(&m.totalConns),
		})
		m.mu.RUnlock()
	}
	return out
}

func extractRootDomain(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if net.ParseIP(host) != nil {
		return host
	}
	parts := strings.Split(host, ".")
	if len(parts) <= 2 {
		return host
	}
	// Handle common 2-level public suffixes (.co.th, .or.th, .ac.th, .co.uk, .com.au, etc.)
	last2 := parts[len(parts)-2] + "." + parts[len(parts)-1]
	twoLevel := map[string]bool{
		"co.th": true, "or.th": true, "ac.th": true, "go.th": true, "in.th": true, "mi.th": true, "net.th": true,
		"co.uk": true, "org.uk": true, "com.au": true, "co.jp": true, "com.sg": true, "com.tw": true, "com.hk": true,
	}
	if twoLevel[last2] && len(parts) >= 3 {
		return parts[len(parts)-3] + "." + last2
	}
	return last2
}

// pickCandidates returns ordered candidate interfaces to dial for a new connection.
func (b *Balancer) pickCandidates() []*managedIf {
	return b.pickCandidatesForHost("", "")
}

func (b *Balancer) pickCandidatesForHost(addr string, forceMode Mode) []*managedIf {
	b.mu.RLock()
	mode := b.mode
	if forceMode != "" {
		mode = forceMode
	}
	var healthyEnabled []*managedIf
	var fallbackEnabled []*managedIf
	healthyByName := make(map[string]*managedIf)
	for _, name := range b.order {
		m := b.ifaces[name]
		if m == nil {
			continue
		}
		m.mu.RLock()
		en := m.enabled
		hl := m.healthy
		m.mu.RUnlock()
		if !en {
			continue
		}
		if hl {
			healthyEnabled = append(healthyEnabled, m)
			healthyByName[name] = m
		} else {
			fallbackEnabled = append(fallbackEnabled, m)
		}
	}
	b.mu.RUnlock()

	if len(healthyEnabled) == 0 {
		return fallbackEnabled
	}
	if len(healthyEnabled) == 1 || mode == ModeFailover {
		// In failover mode, sort by weight descending (highest priority first)
		if mode == ModeFailover && len(healthyEnabled) > 1 {
			bestIdx := 0
			bestWeight := -1
			for i, m := range healthyEnabled {
				m.mu.RLock()
				w := m.weight
				m.mu.RUnlock()
				if w > bestWeight {
					bestWeight = w
					bestIdx = i
				}
			}
			ordered := make([]*managedIf, 0, len(healthyEnabled))
			ordered = append(ordered, healthyEnabled[bestIdx])
			for i, m := range healthyEnabled {
				if i != bestIdx {
					ordered = append(ordered, m)
				}
			}
			return append(ordered, fallbackEnabled...)
		}
		return append(healthyEnabled, fallbackEnabled...)
	}

	// Smart Sticky Mode: pin each root domain to 1 consistent healthy interface
	var domainKey string
	if mode == ModeSmart && addr != "" {
		domainKey = extractRootDomain(addr)
		now := time.Now()
		b.stickyMu.RLock()
		entry, ok := b.sticky[domainKey]
		b.stickyMu.RUnlock()
		if ok && now.Before(entry.expiresAt) {
			if pinned, stillHealthy := healthyByName[entry.ifaceName]; stillHealthy {
				ordered := make([]*managedIf, 0, len(healthyEnabled)+len(fallbackEnabled))
				ordered = append(ordered, pinned)
				for _, m := range healthyEnabled {
					if m != pinned {
						ordered = append(ordered, m)
					}
				}
				return append(ordered, fallbackEnabled...)
			}
		}
	}

	// Smooth interleaved weighted round-robin pool so equal weights alternate 1-by-1
	maxW := 0
	weights := make([]int, len(healthyEnabled))
	for i, m := range healthyEnabled {
		m.mu.RLock()
		w := m.weight
		m.mu.RUnlock()
		if w < 1 {
			w = 1
		}
		weights[i] = w
		if w > maxW {
			maxW = w
		}
	}
	var weightedPool []*managedIf
	for step := 0; step < maxW; step++ {
		for i, m := range healthyEnabled {
			if step < weights[i] {
				weightedPool = append(weightedPool, m)
			}
		}
	}
	idx := atomic.AddUint64(&b.rrCursor, 1) - 1
	primary := weightedPool[idx%uint64(len(weightedPool))]

	if mode == ModeSmart && domainKey != "" {
		b.stickyMu.Lock()
		if b.sticky == nil {
			b.sticky = make(map[string]stickyEntry)
		}
		b.sticky[domainKey] = stickyEntry{
			ifaceName: primary.name,
			expiresAt: time.Now().Add(30 * time.Minute),
		}
		b.stickyMu.Unlock()
	}

	ordered := make([]*managedIf, 0, len(healthyEnabled)+len(fallbackEnabled))
	ordered = append(ordered, primary)
	for _, m := range healthyEnabled {
		if m != primary {
			ordered = append(ordered, m)
		}
	}
	return append(ordered, fallbackEnabled...)
}

// TrackedConn wraps a net.Conn to record real Tx/Rx bytes and active connections.
type TrackedConn struct {
	net.Conn
	mi     *managedIf
	closed int32
}

func (tc *TrackedConn) Read(p []byte) (int, error) {
	n, err := tc.Conn.Read(p)
	if n > 0 {
		atomic.AddUint64(&tc.mi.totalRx, uint64(n))
	}
	return n, err
}

func (tc *TrackedConn) Write(p []byte) (int, error) {
	n, err := tc.Conn.Write(p)
	if n > 0 {
		atomic.AddUint64(&tc.mi.totalTx, uint64(n))
	}
	return n, err
}

func (tc *TrackedConn) Close() error {
	if atomic.CompareAndSwapInt32(&tc.closed, 0, 1) {
		atomic.AddInt64(&tc.mi.activeConns, -1)
	}
	return tc.Conn.Close()
}

func (tc *TrackedConn) InterfaceName() string {
	return tc.mi.name
}

// DialContext dials target address using the balancer's active mode.
func (b *Balancer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return b.DialContextWithMode(ctx, network, addr, "")
}

// DialContextWithMode dials target address using forceMode (or the balancer's current mode if empty),
// automatically failing over to the next available interface if dialing fails.
func (b *Balancer) DialContextWithMode(ctx context.Context, network, addr string, forceMode Mode) (net.Conn, error) {
	// Loopback targets bypass multi-WAN local binding
	host, _, err := net.SplitHostPort(addr)
	if err == nil {
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		}
		if host == "localhost" {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		}
	}

	candidates := b.pickCandidatesForHost(addr, forceMode)
	if len(candidates) == 0 {
		return nil, errors.New("no enabled network interfaces available")
	}

	var lastErr error
	for _, mi := range candidates {
		mi.mu.RLock()
		localIP := mi.ip
		mi.mu.RUnlock()

		ip := net.ParseIP(localIP)
		if ip == nil {
			continue
		}

		dialer := &net.Dialer{
			Timeout:   8 * time.Second,
			KeepAlive: 30 * time.Second,
			LocalAddr: &net.TCPAddr{IP: ip, Port: 0},
		}
		conn, dialErr := dialer.DialContext(ctx, "tcp4", addr)
		if dialErr == nil {
			atomic.AddInt64(&mi.activeConns, 1)
			atomic.AddUint64(&mi.totalConns, 1)
			return &TrackedConn{Conn: conn, mi: mi}, nil
		}
		lastErr = dialErr
	}

	return nil, fmt.Errorf("all interfaces failed to dial %s: %w", addr, lastErr)
}
