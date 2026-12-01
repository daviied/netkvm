// Package update checks GitHub releases and downloads verified installers.
package update

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const Repo = "daviied/netkvm"

var apiURL = "https://api.github.com/repos/" + Repo + "/releases/latest"

type Release struct {
	Version string            `json:"version"` // without leading v
	URL     string            `json:"url"`
	Assets  map[string]string `json:"-"` // name -> download URL
}

var client = &http.Client{Timeout: 5 * time.Minute}

// Latest returns the newest published release.
func Latest(ctx context.Context) (*Release, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", apiURL, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "netkvm-updater")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub: %s", resp.Status)
	}
	var r struct {
		Tag    string `json:"tag_name"`
		URL    string `json:"html_url"`
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&r); err != nil {
		return nil, err
	}
	rel := &Release{Version: strings.TrimPrefix(r.Tag, "v"), URL: r.URL, Assets: map[string]string{}}
	for _, a := range r.Assets {
		rel.Assets[a.Name] = a.URL
	}
	return rel, nil
}

func parse(v string) ([3]int, bool) {
	var out [3]int
	p := strings.SplitN(strings.TrimPrefix(v, "v"), ".", 3)
	if len(p) != 3 {
		return out, false
	}
	for i, s := range p {
		s = strings.SplitN(s, "-", 2)[0]
		n, err := strconv.Atoi(s)
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// Newer reports whether latest is a higher version than current.
// Development builds ("dev") never update.
func Newer(latest, current string) bool {
	l, ok1 := parse(latest)
	c, ok2 := parse(current)
	if !ok1 || !ok2 {
		return false
	}
	for i := 0; i < 3; i++ {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return false
}

// AssetName returns the installer file name for this platform.
func AssetName(component, version string) string {
	switch {
	case component == "host":
		return fmt.Sprintf("netkvm-host_%s_%s.deb", version, runtime.GOARCH)
	case runtime.GOOS == "windows":
		return fmt.Sprintf("NetKVM-Client-%s-windows-x64-setup.exe", version)
	case runtime.GOOS == "darwin":
		return fmt.Sprintf("NetKVM-Client-%s-macos.pkg", version)
	default:
		return fmt.Sprintf("netkvm-client_%s_%s.deb", version, runtime.GOARCH)
	}
}

// Download fetches an asset into dir and checks it against SHA256SUMS.
func Download(ctx context.Context, rel *Release, name, dir string) (string, error) {
	sumsURL, ok := rel.Assets["SHA256SUMS"]
	if !ok {
		return "", errors.New("release has no SHA256SUMS; refusing to install")
	}
	url, ok := rel.Assets[name]
	if !ok {
		return "", fmt.Errorf("release has no %s", name)
	}
	want, err := expectedSum(ctx, sumsURL, name)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	dst := filepath.Join(dir, name)
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	req.Header.Set("User-Agent", "netkvm-updater")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("download: %s", resp.Status)
	}
	f, err := os.OpenFile(dst+".part", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, 500<<20))
	f.Close()
	if err != nil {
		os.Remove(dst + ".part")
		return "", err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		os.Remove(dst + ".part")
		return "", fmt.Errorf("checksum mismatch for %s", name)
	}
	return dst, os.Rename(dst+".part", dst)
}

func expectedSum(ctx context.Context, url, name string) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	req.Header.Set("User-Agent", "netkvm-updater")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", fmt.Errorf("%s not listed in SHA256SUMS", name)
}

// Status is shared by host and client UIs.
type Status struct {
	Current    string    `json:"current"`
	Latest     string    `json:"latest"`
	Available  bool      `json:"available"`
	URL        string    `json:"url"`
	CheckedAt  time.Time `json:"checked_at"`
	Error      string    `json:"error"`
	Installing bool      `json:"installing"`
	Auto       bool      `json:"auto"`
	AutoSilent bool      `json:"auto_silent"` // this platform can install without a prompt
}

// Checker periodically checks for updates.
type Checker struct {
	mu      sync.Mutex
	st      Status
	rel     *Release
	Install func(*Release) error // platform install; nil = not supported
	Auto    func() bool          // whether auto-install is on
	Silent  bool
	OnState func()
}

func NewChecker(current string) *Checker {
	return &Checker{st: Status{Current: current}}
}

func (c *Checker) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.st
	if c.Auto != nil {
		s.Auto = c.Auto()
	}
	s.AutoSilent = c.Silent
	return s
}

func (c *Checker) notify() {
	if c.OnState != nil {
		go c.OnState()
	}
}

// Check queries GitHub now.
func (c *Checker) Check() Status {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rel, err := Latest(ctx)
	c.mu.Lock()
	c.st.CheckedAt = time.Now()
	if err != nil {
		c.st.Error = err.Error()
	} else {
		c.st.Error = ""
		c.rel = rel
		c.st.Latest, c.st.URL = rel.Version, rel.URL
		c.st.Available = Newer(rel.Version, c.st.Current)
	}
	c.mu.Unlock()
	c.notify()
	return c.Status()
}

// InstallNow downloads and installs the latest release.
func (c *Checker) InstallNow() error {
	c.mu.Lock()
	rel, avail, busy := c.rel, c.st.Available, c.st.Installing
	if busy {
		c.mu.Unlock()
		return errors.New("update already running")
	}
	if rel == nil || !avail {
		c.mu.Unlock()
		return errors.New("no update available")
	}
	if c.Install == nil {
		c.mu.Unlock()
		return errors.New("updates are not supported here")
	}
	c.st.Installing = true
	c.mu.Unlock()
	c.notify()
	err := c.Install(rel)
	c.mu.Lock()
	c.st.Installing = false
	if err != nil {
		c.st.Error = "install: " + err.Error()
	}
	c.mu.Unlock()
	c.notify()
	return err
}

// Run checks after a short delay and then every 6 hours; it installs
// automatically when Auto() is true and the platform is silent.
func (c *Checker) Run(first time.Duration) {
	time.Sleep(first)
	for {
		st := c.Check()
		if st.Available && c.Silent && c.Auto != nil && c.Auto() {
			if err := c.InstallNow(); err != nil {
				c.mu.Lock()
				c.st.Error = "auto update: " + err.Error()
				c.mu.Unlock()
			}
		}
		time.Sleep(6 * time.Hour)
	}
}
