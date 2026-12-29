package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

const (
	defaultListenAddr       = "0.0.0.0:18080"
	defaultUserAgent        = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	defaultClientCIDRs      = "100.64.0.0/10,127.0.0.0/8,::1/128,172.16.0.0/12"
	maxResponseBytes  int64 = 32 << 20 // 32 MiB
)

func parseAllowedHosts(envVal string) map[string]struct{} {
	set := make(map[string]struct{})
	for _, p := range strings.Split(envVal, ",") {
		if h := strings.ToLower(strings.TrimSpace(p)); h != "" {
			set[h] = struct{}{}
		}
	}
	return set
}

func parseAllowedCIDRs(envVal string) ([]*net.IPNet, error) {
	raw := strings.TrimSpace(envVal)
	if raw == "" {
		raw = defaultClientCIDRs
	}
	var nets []*net.IPNet
	for _, part := range strings.Split(raw, ",") {
		cidr := strings.TrimSpace(part)
		if cidr == "" {
			continue
		}
		_, ipNet, err := net.ParseCIDR(cidr)
		if err != nil {
			return nil, fmt.Errorf("invalid CIDR %q: %w", cidr, err)
		}
		nets = append(nets, ipNet)
	}
	return nets, nil
}

func isAllowedClientIP(remoteAddr string, allowed []*net.IPNet) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		host = strings.TrimSpace(remoteAddr)
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	for _, n := range allowed {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func isAllowedTargetURL(rawURL string, allowed map[string]struct{}) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return false
	}
	_, ok := allowed[host]
	return ok
}

type relayHandler struct {
	allowedHosts map[string]struct{}
	allowedCIDRs []*net.IPNet
	client       *http.Client
}

func newRelayHandler(allowedHosts map[string]struct{}, allowedCIDRs []*net.IPNet, client *http.Client) *relayHandler {
	if client == nil {
		client = &http.Client{
			Timeout: 25 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("too many redirects")
				}
				if !isAllowedTargetURL(req.URL.String(), allowedHosts) {
					return errors.New("redirect target not allowed")
				}
				return nil
			},
		}
	}
	return &relayHandler{
		allowedHosts: allowedHosts,
		allowedCIDRs: allowedCIDRs,
		client:       client,
	}
}

func (h *relayHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !isAllowedClientIP(r.RemoteAddr, h.allowedCIDRs) {
		http.Error(w, "Client IP not allowed", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	switch r.URL.Path {
	case "/health":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	case "/fetch":
		h.handleFetch(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (h *relayHandler) handleFetch(w http.ResponseWriter, r *http.Request) {
	targetURL := strings.TrimSpace(r.URL.Query().Get("url"))
	if !isAllowedTargetURL(targetURL, h.allowedHosts) {
		http.Error(w, "Target URL not allowed", http.StatusForbidden)
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, targetURL, nil)
	if err != nil {
		http.Error(w, "Invalid target URL", http.StatusBadRequest)
		return
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Accept-Language", "ja,en-US;q=0.9,en;q=0.8")

	resp, err := h.client.Do(req)
	if err != nil {
		http.Error(w, fmt.Sprintf("Relay fetch error: %v", err), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		http.Error(w, fmt.Sprintf("Relay read error: %v", err), http.StatusBadGateway)
		return
	}

	ctype := resp.Header.Get("Content-Type")
	if ctype == "" {
		ctype = "text/html; charset=utf-8"
	}
	w.Header().Set("Content-Type", ctype)
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(body)
}

func main() {
	addr := flag.String("addr", defaultListenAddr, "listen address")
	flag.Parse()

	allowedHosts := parseAllowedHosts(os.Getenv("HTTP_RELAY_ALLOWED_HOSTS"))
	allowedCIDRs, err := parseAllowedCIDRs(os.Getenv("HTTP_RELAY_ALLOWED_CLIENT_CIDRS"))
	if err != nil {
		log.Fatalf("[http-relay] config error: %v", err)
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           newRelayHandler(allowedHosts, allowedCIDRs, nil),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      35 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("[http-relay] listening on %s (allowed_hosts=%d)", *addr, len(allowedHosts))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("[http-relay] server error: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}
