//go:build linux

package host

import (
	"context"
	"fmt"
	"os/exec"
	"time"

	"github.com/daviied/netkvm/internal/update"
)

// StartUpdater checks GitHub for new host releases and installs them.
func (h *Hub) StartUpdater(version string) {
	u := update.NewChecker(version)
	u.Silent = true
	u.Auto = func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.cfg.AutoUpdate
	}
	u.Install = installHostUpdate
	h.upd = u
	go u.Run(2 * time.Minute)
}

func installHostUpdate(rel *update.Release) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	path, err := update.Download(ctx, rel, update.AssetName("host", rel.Version), "/var/lib/netkvm/updates")
	if err != nil {
		return err
	}
	logf("installing update %s", rel.Version)
	// Run apt outside this service's cgroup: the package restarts the service.
	unit := fmt.Sprintf("netkvm-update-%d", time.Now().Unix())
	out, err := exec.Command("systemd-run", "--unit", unit, "--collect",
		"--setenv=DEBIAN_FRONTEND=noninteractive",
		"/usr/bin/apt-get", "install", "-y", "--allow-downgrades", path).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, out)
	}
	return nil
}
