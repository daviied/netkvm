//go:build linux

package host

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed web
var webFS embed.FS

type webServer struct {
	h        *Hub
	mu       sync.Mutex
	sessions map[string]time.Time
}

const sessionCookie = "netkvm_session"

func (h *Hub) ServeWeb(addr string) error {
	ws := &webServer{h: h, sessions: map[string]time.Time{}}
	sub, _ := fs.Sub(webFS, "web")
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.FS(sub)))
	mux.HandleFunc("POST /api/login", ws.login)
	mux.HandleFunc("POST /api/logout", ws.logout)
	mux.HandleFunc("GET /api/state", ws.auth(ws.state))
	mux.HandleFunc("POST /api/device", ws.auth(ws.device))
	mux.HandleFunc("POST /api/switch", ws.auth(ws.switchAll))
	mux.HandleFunc("POST /api/hotkeys", ws.auth(ws.hotkeys))
	mux.HandleFunc("POST /api/password", ws.auth(ws.password))
	mux.HandleFunc("POST /api/forget", ws.auth(ws.forget))
	mux.HandleFunc("POST /api/client", ws.auth(ws.clientSettings))
	mux.HandleFunc("POST /api/backlight", ws.auth(ws.backlight))
	mux.HandleFunc("POST /api/powercycle", ws.auth(ws.powerCycle))
	mux.HandleFunc("POST /api/gdb", ws.auth(ws.gdbSettings))
	mux.HandleFunc("POST /api/update", ws.auth(ws.updateAction))
	mux.HandleFunc("GET /api/logi", ws.auth(ws.logiList))
	mux.HandleFunc("POST /api/logi", ws.auth(ws.logiSave))
	logf("web UI on %s", addr)
	srv := &http.Server{Addr: addr, Handler: secHeaders(mux), ReadHeaderTimeout: 10 * time.Second}
	ln, err := h.listenTCP(addr)
	if err != nil {
		return err
	}
	return srv.Serve(ln)
}

func secHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, v any) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return false
	}
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<16)).Decode(v) == nil
}

func (ws *webServer) auth(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		ok := false
		if err == nil {
			ws.mu.Lock()
			exp, found := ws.sessions[c.Value]
			ok = found && time.Now().Before(exp)
			ws.mu.Unlock()
		}
		if !ok {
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

func (ws *webServer) login(w http.ResponseWriter, r *http.Request) {
	var req struct{ Password string }
	if !readJSON(r, &req) {
		http.Error(w, "bad request", 400)
		return
	}
	ws.h.mu.Lock()
	ok := ws.h.cfg.CheckPassword(req.Password)
	ws.h.mu.Unlock()
	if !ok {
		time.Sleep(time.Second)
		http.Error(w, "wrong password", http.StatusUnauthorized)
		return
	}
	b := make([]byte, 32)
	rand.Read(b)
	tok := hex.EncodeToString(b)
	ws.mu.Lock()
	for k, exp := range ws.sessions {
		if time.Now().After(exp) {
			delete(ws.sessions, k)
		}
	}
	ws.sessions[tok] = time.Now().Add(30 * 24 * time.Hour)
	ws.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: tok, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		MaxAge: 30 * 24 * 3600})
	writeJSON(w, map[string]bool{"ok": true})
}

func (ws *webServer) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		ws.mu.Lock()
		delete(ws.sessions, c.Value)
		ws.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1})
	writeJSON(w, map[string]bool{"ok": true})
}

type webDevice struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	VID        string   `json:"vid"`
	PID        string   `json:"pid"`
	Mode       string   `json:"mode"`
	CfgMode    string   `json:"cfg_mode"`
	Owner      string   `json:"owner"`
	Follow     bool     `json:"follow"`
	AttachedTo string   `json:"attached_to"`
	Error      string   `json:"error"`
	Nodes      int      `json:"nodes"`
	Keyboard   bool     `json:"keyboard"`
	Cycling    bool     `json:"cycling"`
	STLink     bool     `json:"stlink"`
	GDB        *GDBInfo `json:"gdb,omitempty"`
}

func (ws *webServer) state(w http.ResponseWriter, r *http.Request) {
	h := ws.h
	upd := h.updStatus() // takes h.mu itself
	h.mu.Lock()
	defer h.mu.Unlock()
	var devs []webDevice
	for _, d := range h.devices {
		devs = append(devs, webDevice{ID: d.ID, Name: d.Name, VID: d.VID, PID: d.PID, Mode: d.Mode,
			CfgMode: d.CfgMode, Owner: d.Owner, Follow: d.Follow, AttachedTo: d.attachedTo,
			Error: d.bindErr, Nodes: len(d.readers), Keyboard: d.kbd, Cycling: h.cycling[d.ID],
			STLink: isSTLink(d.VID, d.PID), GDB: h.gdbInfo(d)})
	}
	sort.Slice(devs, func(i, j int) bool { return devs[i].ID < devs[j].ID })
	st := h.stateFor("")
	writeJSON(w, map[string]any{
		"devices":     devs,
		"clients":     st.Clients,
		"hotkeys":     h.cfg.Hotkeys,
		"fingerprint": h.Fingerprint,
		"version":     h.Version,
		"backlight":   map[string]any{"idle_sec": h.cfg.BacklightIdleSec, "keep_on_sleep": h.cfg.BacklightKeepOnSleep},
		"update":      upd,
		"client_port": h.cfg.ClientPort,
	})
}

func (ws *webServer) device(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     string  `json:"id"`
		Owner  *string `json:"owner"`
		Mode   *string `json:"mode"`
		Follow *bool   `json:"follow"`
		Name   *string `json:"name"`
	}
	if !readJSON(r, &req) {
		http.Error(w, "bad request", 400)
		return
	}
	h := ws.h
	h.mu.Lock()
	defer h.mu.Unlock()
	d := h.devices[req.ID]
	if d == nil {
		http.Error(w, "no such device", 404)
		return
	}
	dc := h.devCfg(d.Key)
	if req.Owner != nil {
		h.setOwner(d, *req.Owner)
	}
	if req.Follow != nil {
		d.Follow, dc.Follow = *req.Follow, *req.Follow
	}
	if req.Name != nil {
		dc.Name = strings.TrimSpace(*req.Name)
		if dc.Name != "" {
			d.Name = dc.Name
		}
	}
	if req.Mode != nil {
		switch *req.Mode {
		case "gdb":
			if !isSTLink(d.VID, d.PID) {
				http.Error(w, "GDB mode is only for ST-Link probes", 400)
				return
			}
			dc.Mode, d.CfgMode = "gdb", "gdb"
			if d.Mode != "gdb" {
				h.applyMode(d, "gdb")
			}
			h.gdbPorts(dc)
		case "auto", "input", "usb", "ignore":
			dc.Mode, d.CfgMode = *req.Mode, *req.Mode
			if *req.Mode != "auto" && *req.Mode != d.Mode {
				h.applyMode(d, *req.Mode)
			}
			if *req.Mode == "auto" {
				d.seen = 0
				h.applyMode(d, "pending")
			}
		}
	}
	h.markSave()
	h.markDirty()
	writeJSON(w, map[string]bool{"ok": true})
}

func (ws *webServer) switchAll(w http.ResponseWriter, r *http.Request) {
	var req struct{ Target string }
	if !readJSON(r, &req) {
		http.Error(w, "bad request", 400)
		return
	}
	ws.h.mu.Lock()
	ws.h.switchAll(req.Target)
	ws.h.mu.Unlock()
	writeJSON(w, map[string]bool{"ok": true})
}

func (ws *webServer) hotkeys(w http.ResponseWriter, r *http.Request) {
	var req []Hotkey
	if !readJSON(r, &req) {
		http.Error(w, "bad request", 400)
		return
	}
	var clean []Hotkey
	for _, hk := range req {
		if len(hk.Keys) == 0 || len(hk.Keys) > 6 || hk.Target == "" {
			continue
		}
		clean = append(clean, hk)
	}
	ws.h.mu.Lock()
	ws.h.cfg.Hotkeys = clean
	ws.h.markSave()
	ws.h.mu.Unlock()
	writeJSON(w, map[string]bool{"ok": true})
}

func (ws *webServer) password(w http.ResponseWriter, r *http.Request) {
	var req struct{ Current, New string }
	if !readJSON(r, &req) || len(req.New) < 4 {
		http.Error(w, "new password too short", 400)
		return
	}
	h := ws.h
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.cfg.CheckPassword(req.Current) {
		http.Error(w, "current password is wrong", 403)
		return
	}
	h.cfg.SetPassword(req.New)
	h.markSave()
	writeJSON(w, map[string]bool{"ok": true})
}

func (ws *webServer) clientSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		WoL  bool   `json:"wol"`
	}
	if !readJSON(r, &req) || req.Name == "" {
		http.Error(w, "bad request", 400)
		return
	}
	h := ws.h
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg.Clients == nil {
		h.cfg.Clients = map[string]*ClientCfg{}
	}
	cc := h.cfg.Clients[req.Name]
	if cc == nil {
		cc = &ClientCfg{}
		h.cfg.Clients[req.Name] = cc
	}
	cc.WoL = req.WoL
	h.markSave()
	h.markDirty()
	writeJSON(w, map[string]bool{"ok": true})
}

func (ws *webServer) backlight(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IdleSec     int  `json:"idle_sec"`
		KeepOnSleep bool `json:"keep_on_sleep"`
	}
	if !readJSON(r, &req) || req.IdleSec < 0 || req.IdleSec > 86400 {
		http.Error(w, "bad request", 400)
		return
	}
	h := ws.h
	h.mu.Lock()
	h.cfg.BacklightIdleSec, h.cfg.BacklightKeepOnSleep = req.IdleSec, req.KeepOnSleep
	h.markSave()
	h.markDirty()
	h.mu.Unlock()
	if h.logi != nil {
		h.logi.wake()
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (ws *webServer) powerCycle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if !readJSON(r, &req) || req.ID == "" {
		http.Error(w, "bad request", 400)
		return
	}
	ws.h.mu.Lock()
	ok := ws.h.devices[req.ID] != nil && !ws.h.cycling[req.ID]
	ws.h.mu.Unlock()
	if !ok {
		http.Error(w, "no such device, or already power cycling", 409)
		return
	}
	go ws.h.PowerCycle(req.ID)
	writeJSON(w, map[string]bool{"ok": true})
}

func (ws *webServer) gdbSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     string  `json:"id"`
		Target *string `json:"target"` // "" = auto
		Baud   *int    `json:"baud"`
	}
	if !readJSON(r, &req) {
		http.Error(w, "bad request", 400)
		return
	}
	h := ws.h
	h.mu.Lock()
	defer h.mu.Unlock()
	d := h.devices[req.ID]
	if d == nil || !isSTLink(d.VID, d.PID) {
		http.Error(w, "no such ST-Link", 404)
		return
	}
	dc := h.devCfg(d.Key)
	if req.Target != nil {
		t := *req.Target
		ok := t == ""
		for _, f := range STM32Families {
			ok = ok || f == t
		}
		if !ok {
			http.Error(w, "unknown target", 400)
			return
		}
		dc.Target = t
		h.restartGDB(d.ID)
	}
	if req.Baud != nil {
		if _, ok := baudRates[*req.Baud]; !ok {
			http.Error(w, "unsupported baud rate", 400)
			return
		}
		dc.Baud = *req.Baud
		if g := h.gdb[d.ID]; g != nil {
			g.dropSerial() // the next connection uses the new rate
		}
	}
	h.markSave()
	h.markDirty()
	writeJSON(w, map[string]bool{"ok": true})
}

func (ws *webServer) forget(w http.ResponseWriter, r *http.Request) {
	var req struct{ Name string }
	if !readJSON(r, &req) {
		http.Error(w, "bad request", 400)
		return
	}
	h := ws.h
	h.mu.Lock()
	defer h.mu.Unlock()
	var keep []string
	for _, n := range h.cfg.KnownClients {
		if n != req.Name {
			keep = append(keep, n)
		}
	}
	h.cfg.KnownClients = keep
	delete(h.cfg.Clients, req.Name)
	h.markSave()
	h.markDirty()
	writeJSON(w, map[string]bool{"ok": true})
}

func (h *Hub) updStatus() any {
	if h.upd == nil {
		return nil
	}
	return h.upd.Status()
}

func (ws *webServer) logiList(w http.ResponseWriter, r *http.Request) {
	if ws.h.logi == nil {
		writeJSON(w, LogiList{Devices: []*LogiInfo{}})
		return
	}
	writeJSON(w, ws.h.logi.List(r.URL.Query().Get("fresh") == "1"))
}

func (ws *webServer) logiSave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID       string   `json:"id"`
		Settings *LogiCfg `json:"settings"`
	}
	if !readJSON(r, &req) || req.Settings == nil || ws.h.logi == nil {
		http.Error(w, "bad request", 400)
		return
	}
	inf, err := ws.h.logi.Save(req.ID, req.Settings)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	writeJSON(w, inf)
}

func (ws *webServer) updateAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"` // check, install, auto
		Auto   bool   `json:"auto"`
	}
	if !readJSON(r, &req) || ws.h.upd == nil {
		http.Error(w, "bad request", 400)
		return
	}
	u := ws.h.upd
	switch req.Action {
	case "check":
		writeJSON(w, u.Check())
	case "install":
		go u.InstallNow()
		writeJSON(w, map[string]bool{"ok": true})
	case "auto":
		ws.h.mu.Lock()
		ws.h.cfg.AutoUpdate = req.Auto
		ws.h.markSave()
		ws.h.mu.Unlock()
		writeJSON(w, u.Status())
	default:
		http.Error(w, "bad action", 400)
	}
}
