package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"multiwan/internal/autostart"
	"multiwan/internal/balancer"
	"multiwan/internal/config"
	"multiwan/internal/launcher"
	"multiwan/internal/netif"
	"multiwan/internal/proxy"
	"multiwan/internal/sysproxy"
	"multiwan/internal/tray"
	"multiwan/internal/ui"
)

func isAlreadyRunning(uiURL string) bool {
	client := &http.Client{Timeout: 500 * time.Millisecond}
	resp, err := client.Get(uiURL + "/api/status")
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func main() {
	uiAddr := flag.String("ui", "127.0.0.1:8899", "Web dashboard listen address")
	httpAddr := flag.String("http", "127.0.0.1:8888", "HTTP/HTTPS proxy listen address (Smart Sticky)")
	turboAddr := flag.String("turbo", "127.0.0.1:8889", "Turbo HTTP/HTTPS proxy listen address (Per-connection split for IDM)")
	socksAddr := flag.String("socks5", "127.0.0.1:1080", "SOCKS5 proxy listen address")
	noBrowser := flag.Bool("no-browser", false, "Do not auto-open app window on startup")
	minimized := flag.Bool("minimized", false, "Start silently in System Tray without opening GUI window")
	flag.Parse()

	dashboardURL := fmt.Sprintf("http://%s", *uiAddr)

	// Single-instance check: if already running, ask the running instance to reveal its window and exit
	if isAlreadyRunning(dashboardURL) {
		if !*noBrowser {
			client := &http.Client{Timeout: 1 * time.Second}
			resp, err := client.Post(dashboardURL+"/api/window/show", "application/json", nil)
			if err == nil {
				_ = resp.Body.Close()
			}
		}
		return
	}

	cfgStore := config.Load(config.DefaultConfigPath())
	initialCfg := cfgStore.Get()

	bal := balancer.NewWithConfig(initialCfg)
	bal.Start()
	defer bal.Stop()
	sysproxy.RegisterConsoleCleanup()
	defer sysproxy.Cleanup()

	httpProxy := proxy.NewHTTPProxy(*httpAddr, bal, "")
	if err := httpProxy.Start(); err != nil {
		log.Fatalf("Failed to start HTTP proxy on %s: %v", *httpAddr, err)
	}

	turboProxy := proxy.NewHTTPProxy(*turboAddr, bal, balancer.ModeBalance)
	if err := turboProxy.Start(); err != nil {
		log.Fatalf("Failed to start Turbo proxy on %s: %v", *turboAddr, err)
	}

	socksProxy := proxy.NewSOCKS5Proxy(*socksAddr, bal)
	if err := socksProxy.Start(); err != nil {
		log.Fatalf("Failed to start SOCKS5 proxy on %s: %v", *socksAddr, err)
	}

	quitCh := make(chan struct{})
	var quitOnce sync.Once
	triggerQuit := func() {
		quitOnce.Do(func() { close(quitCh) })
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/x-icon")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(ui.FaviconICO)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(ui.IndexHTML)
	})

	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		cfg := cfgStore.Get()
		resp := map[string]any{
			"version":            "1.2.1",
			"dataDir":            config.AppDataDir(),
			"mode":               bal.GetMode(),
			"language":           cfg.Language,
			"httpProxy":          *httpAddr,
			"turboProxy":         *turboAddr,
			"socks5Proxy":        *socksAddr,
			"systemProxyEnabled": sysproxy.IsEnabled(),
			"autoStartEnabled":   autostart.IsEnabled(),
			"showVirtual":        cfg.ShowVirtual,
			"bypassDomains":      cfg.BypassDomains,
			"interfaces":         bal.Snapshot(),
		}
		_ = json.NewEncoder(w).Encode(resp)
	})

	mux.HandleFunc("/api/mode", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Mode balancer.Mode `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := bal.SetMode(body.Mode); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_ = cfgStore.Update(func(c *config.AppConfig) {
			c.Mode = string(body.Mode)
		})
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/interface", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Name    string `json:"name"`
			Enabled *bool  `json:"enabled"`
			Weight  *int   `json:"weight"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := bal.UpdateInterface(body.Name, body.Enabled, body.Weight); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// Persist updated interface prefs
		snap := bal.Snapshot()
		_ = cfgStore.Update(func(c *config.AppConfig) {
			for _, st := range snap {
				if st.Name == body.Name {
					c.Interfaces[st.Name] = config.InterfacePref{
						Enabled: st.Enabled,
						Weight:  st.Weight,
					}
				}
			}
		})
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/prefs", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			ShowVirtual *bool   `json:"showVirtual"`
			Language    *string `json:"language"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_ = cfgStore.Update(func(c *config.AppConfig) {
			if body.ShowVirtual != nil {
				c.ShowVirtual = *body.ShowVirtual
			}
			if body.Language != nil {
				c.Language = *body.Language
			}
		})
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/bypass", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Domains []string `json:"domains"`
			Reset   bool     `json:"reset"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var updated []string
		_ = cfgStore.Update(func(c *config.AppConfig) {
			if body.Reset {
				c.BypassDomains = config.DefaultBypassDomains()
			} else {
				c.BypassDomains = config.CleanDomains(body.Domains)
			}
			updated = append([]string(nil), c.BypassDomains...)
		})
		_ = sysproxy.UpdateBypass(updated)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"bypassDomains": updated})
	})

	mux.HandleFunc("/api/launch-chrome", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		cfg := cfgStore.Get()
		browserName, err := launcher.LaunchDualWANChrome(*httpAddr, cfg.BypassDomains)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"browser": browserName})
	})

	mux.HandleFunc("/api/launch-edge", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		cfg := cfgStore.Get()
		browserName, err := launcher.LaunchDualWANEdge(*httpAddr, cfg.BypassDomains)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"browser": browserName})
	})

	mux.HandleFunc("/api/wifi-scan", func(w http.ResponseWriter, r *http.Request) {
		nets, err := netif.ScanNearbyWiFi()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"networks": nets})
	})

	mux.HandleFunc("/api/refresh", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err := bal.RefreshInterfaces(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/autostart", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Enabled bool `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var err error
		if body.Enabled {
			err = autostart.Enable()
		} else {
			err = autostart.Disable()
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/sysproxy", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			Enabled bool `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var err error
		if body.Enabled {
			err = sysproxy.Enable(*httpAddr, cfgStore.Get().BypassDomains)
		} else {
			err = sysproxy.Disable()
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/test", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		type item struct {
			OK        bool   `json:"ok"`
			Interface string `json:"interface"`
			Ms        int64  `json:"ms"`
			Error     string `json:"error,omitempty"`
		}
		results := make([]item, 6)
		var wg sync.WaitGroup
		for i := 0; i < 6; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				start := time.Now()
				ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
				defer cancel()
				conn, err := bal.DialContextWithMode(ctx, "tcp", "1.1.1.1:443", balancer.ModeBalance)
				ms := time.Since(start).Milliseconds()
				if err != nil {
					results[idx] = item{OK: false, Ms: ms, Error: err.Error()}
					return
				}
				ifaceName := ""
				if tc, ok := conn.(*balancer.TrackedConn); ok {
					ifaceName = tc.InterfaceName()
				}
				_ = conn.Close()
				results[idx] = item{OK: true, Interface: ifaceName, Ms: ms}
			}(i)
		}
		wg.Wait()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
	})

	mux.HandleFunc("/api/window/show", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		_ = launcher.OpenAppWindow(dashboardURL)
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/window/frameless", func(w http.ResponseWriter, r *http.Request) {
		ok := launcher.ApplyFrameless()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": ok})
	})

	mux.HandleFunc("/api/window/minimize", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		launcher.MinimizeUIWindow()
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/window/toggle-maximize", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		maximized, _ := launcher.ToggleMaximizeUIWindow()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"maximized": maximized})
	})

	mux.HandleFunc("/api/window/close", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		launcher.CloseUIWindow()
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/window/drag-start", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ok := launcher.StartDragUIWindow()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": ok})
	})

	mux.HandleFunc("/api/window/drag-move", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		launcher.UpdateDragUIWindow()
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/window/drag-end", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		launcher.EndDragUIWindow()
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/api/shutdown", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusOK)
		go func() {
			time.Sleep(200 * time.Millisecond)
			triggerQuit()
		}()
	})

	uiServer := &http.Server{
		Addr:              *uiAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		if err := uiServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("UI server error: %v", err)
		}
	}()

	// Native Windows System Tray icon (runs silently in bottom-right tray)
	var trayIcon *tray.Tray
	if !*noBrowser {
		trayIcon = tray.Start(tray.Callbacks{
			OnOpenUI: func() {
				_ = launcher.OpenAppWindow(dashboardURL)
			},
			OnOpenChrome: func() {
				_, _ = launcher.LaunchDualWANChrome(*httpAddr, cfgStore.Get().BypassDomains)
			},
			OnOpenEdge: func() {
				_, _ = launcher.LaunchDualWANEdge(*httpAddr, cfgStore.Get().BypassDomains)
			},
			OnQuit: triggerQuit,
		})
		defer trayIcon.Stop()
		if !*minimized {
			_ = launcher.OpenAppWindow(dashboardURL)
		}
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	select {
	case <-sigCh:
	case <-quitCh:
	}

	sysproxy.Cleanup()
	launcher.ShutdownUIWindow()
	if trayIcon != nil {
		trayIcon.Stop()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = uiServer.Shutdown(ctx)
	_ = httpProxy.Stop(ctx)
	_ = turboProxy.Stop(ctx)
	_ = socksProxy.Stop()
}
