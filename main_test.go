package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestIsAllowedTargetURL(t *testing.T) {
	// 空設定時はすべて拒否（フェイルクローズ）
	empty := parseAllowedHosts("")
	if isAllowedTargetURL("https://example.com/", empty) {
		t.Fatal("expected empty allowlist to deny all URLs")
	}

	allowed := parseAllowedHosts("example.com,sub.example.com")
	if !isAllowedTargetURL("https://example.com/path", allowed) {
		t.Fatal("expected example.com URL to be allowed")
	}
	for _, bad := range []string{
		"http://127.0.0.1:8080/",
		"http://169.254.169.254/latest/meta-data/",
		"file:///etc/passwd",
		"https://other.invalid/",
	} {
		if isAllowedTargetURL(bad, allowed) {
			t.Fatalf("expected %s to be denied", bad)
		}
	}
}

func TestIsAllowedClientIP(t *testing.T) {
	cidrs, err := parseAllowedCIDRs("")
	if err != nil {
		t.Fatal(err)
	}
	for _, okIP := range []string{"100.64.0.1:1234", "100.64.0.2:5555", "127.0.0.1:9999", "172.18.0.1:4444"} {
		if !isAllowedClientIP(okIP, cidrs) {
			t.Fatalf("expected client %s to be allowed", okIP)
		}
	}
	for _, badIP := range []string{"192.168.1.50:1234", "10.0.0.5:1234", "8.8.8.8:1234"} {
		if isAllowedClientIP(badIP, cidrs) {
			t.Fatalf("expected client %s to be denied", badIP)
		}
	}
}

func TestRelayEndpoints(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect-evil" {
			http.Redirect(w, r, "https://other.invalid/", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("ok:" + r.URL.Path))
	}))
	defer upstream.Close()

	u, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	allowedHosts := parseAllowedHosts(u.Hostname())
	allowedCIDRs, err := parseAllowedCIDRs("")
	if err != nil {
		t.Fatal(err)
	}
	h := newRelayHandler(allowedHosts, allowedCIDRs, nil)
	srv := httptest.NewServer(h)
	defer srv.Close()

	// /health
	res, err := http.Get(srv.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || string(body) != "ok\n" {
		t.Fatalf("unexpected health response: %d %q", res.StatusCode, string(body))
	}

	// /fetch allowed
	target := upstream.URL + "/catalog/test"
	res2, err := http.Get(srv.URL + "/fetch?url=" + url.QueryEscape(target))
	if err != nil {
		t.Fatal(err)
	}
	body2, _ := io.ReadAll(res2.Body)
	res2.Body.Close()
	if res2.StatusCode != http.StatusOK || string(body2) != "ok:/catalog/test" {
		t.Fatalf("unexpected fetch response: %d %q", res2.StatusCode, string(body2))
	}

	// /fetch denied host
	res3, err := http.Get(srv.URL + "/fetch?url=" + url.QueryEscape("https://other.invalid/"))
	if err != nil {
		t.Fatal(err)
	}
	res3.Body.Close()
	if res3.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", res3.StatusCode)
	}

	// /fetch open redirect blocked
	res4, err := http.Get(srv.URL + "/fetch?url=" + url.QueryEscape(upstream.URL+"/redirect-evil"))
	if err != nil {
		t.Fatal(err)
	}
	res4.Body.Close()
	if res4.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 on blocked redirect, got %d", res4.StatusCode)
	}

	// non-allowed client IP blocked at handler level
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	req.RemoteAddr = "192.168.1.100:54321"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for LAN client IP, got %d", rec.Code)
	}
}
