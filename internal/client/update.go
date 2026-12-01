package client

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/daviied/netkvm/internal/update"
)

// StartUpdater checks GitHub for new client releases.
// Windows installs silently when auto update is on; macOS and Linux need a
// password prompt, so they only offer the Install button.
func (c *Client) StartUpdater() {
	u := update.NewChecker(Version)
	u.Silent = runtime.GOOS == "windows"
	u.Auto = func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.cfg.AutoUpdate
	}
	u.Install = func(rel *update.Release) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		dir := filepath.Join(os.TempDir(), "netkvm-update")
		path, err := update.Download(ctx, rel, update.AssetName("client", rel.Version), dir)
		if err != nil {
			return err
		}
		logf("installing update %s from %s", rel.Version, path)
		return installUpdate(path)
	}
	u.OnState = c.changed
	c.upd = u
	go u.Run(30 * time.Second)
}

func (c *Client) UpdateStatus() update.Status {
	if c.upd == nil {
		return update.Status{Current: Version}
	}
	return c.upd.Status()
}

func (c *Client) CheckUpdate() update.Status {
	if c.upd == nil {
		return update.Status{Current: Version}
	}
	return c.upd.Check()
}

func (c *Client) InstallUpdate() error {
	if c.upd == nil {
		return nil
	}
	return c.upd.InstallNow()
}
