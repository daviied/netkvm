package client

import (
	"crypto/subtle"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

//go:embed web
var webFS embed.FS

// UIURL is the control panel URL including the login token.
func UIURL(cfg Config) string {
	return fmt.Sprintf("http://127.0.0.1:%d/?token=%s", cfg.UIPort, cfg.Token)
}

// ListenUI binds the local control panel. It fails if another instance runs.
func ListenUI(cfg Config) (net.Listener, error) {
	return net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", cfg.UIPort))
}

func (c *Client) ServeUI(ln net.Listener) error {
	cfg := c.Config()
	sub, _ := fs.Sub(webFS, "web")
	files := http.FileServer(http.FS(sub))
	mux := http.NewServeMux()
	authed := func(r *http.Request) bool {
		ck, err := r.Cookie("netkvm_client")
		return err == nil && subtle.ConstantTimeCompare([]byte(ck.Value), []byte(cfg.Token)) == 1
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if t := r.URL.Query().Get("token"); t != "" {
			if subtle.ConstantTimeCompare([]byte(t), []byte(cfg.Token)) == 1 {
				http.SetCookie(w, &http.Cookie{Name: "netkvm_client", Value: cfg.Token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
				http.Redirect(w, r, "/", http.StatusFound)
				return
			}
		}
		if !authed(r) {
			http.Error(w, "Open the control panel from the NetKVM tray icon.", http.StatusUnauthorized)
			return
		}
		files.ServeHTTP(w, r)
	})
	api := func(fn func(w http.ResponseWriter, r *http.Request)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !authed(r) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if r.Method == http.MethodPost && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				http.Error(w, "bad content type", http.StatusBadRequest)
				return
			}
			fn(w, r)
		}
	}
	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("GET /api/status", api(func(w http.ResponseWriter, r *http.Request) { reply(w, c.Snapshot()) }))
	mux.HandleFunc("POST /api/settings", api(func(w http.ResponseWriter, r *http.Request) {
		var u SettingsUpdate
		if err := json.NewDecoder(r.Body).Decode(&u); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if err := c.UpdateSettings(u); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		reply(w, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/request", api(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Action, Device string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if err := c.Request(req.Action, req.Device); err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
		reply(w, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("GET /api/update", api(func(w http.ResponseWriter, r *http.Request) { reply(w, c.UpdateStatus()) }))
	mux.HandleFunc("POST /api/update", api(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Action string }
		json.NewDecoder(r.Body).Decode(&req)
		switch req.Action {
		case "check":
			reply(w, c.CheckUpdate())
		case "install":
			go c.InstallUpdate()
			reply(w, map[string]bool{"ok": true})
		default:
			http.Error(w, "bad action", 400)
		}
	}))
	mux.HandleFunc("POST /api/trust", api(func(w http.ResponseWriter, r *http.Request) {
		c.TrustNewFingerprint()
		reply(w, map[string]bool{"ok": true})
	}))
	host := fmt.Sprintf("127.0.0.1:%d", cfg.UIPort)
	alt := fmt.Sprintf("localhost:%d", cfg.UIPort)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host && r.Host != alt { // DNS rebinding guard
			http.Error(w, "bad host", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-cache")
		mux.ServeHTTP(w, r)
	})
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	return srv.Serve(ln)
}

// OpenBrowser opens url in the default browser.
func OpenBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		logf("open browser: %v", err)
		return
	}
	go cmd.Wait()
}
