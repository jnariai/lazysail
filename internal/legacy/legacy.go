// Package legacy knows the names lazysail used when it was called
// lazydomain, so existing installs move over without losing the trusted CA,
// the state or the hosts entries. Everything that still reads an old name
// goes through here, which makes it easy to drop later.
package legacy

import (
	"errors"
	"os"
	"path/filepath"
)

const (
	Name              = "lazydomain"
	ComposeProject    = "lazydomain"
	ContainerName     = "lazydomain-caddy"
	CAName            = "lazydomain Local CA"
	LocalCAPath       = "/usr/local/share/ca-certificates/lazydomain-root.crt"
	HostsBeginPrefix  = "# BEGIN lazydomain"
	HostsEndMarker    = "# END lazydomain"
	DataVolume        = ComposeProject + "_caddy_data"
	ConfigVolume      = ComposeProject + "_caddy_config"
	currentConfigName = "lazysail"
)

// MigrateConfig moves ~/.config/lazydomain to ~/.config/lazysail when only
// the old one exists. It is a no-op on new installs and after the move.
func MigrateConfig() (moved bool, err error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return false, err
	}
	return migrateDir(filepath.Join(base, Name), filepath.Join(base, currentConfigName))
}

func migrateDir(oldDir, newDir string) (bool, error) {
	if _, err := os.Stat(newDir); err == nil {
		return false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if fi, err := os.Stat(oldDir); err != nil || !fi.IsDir() {
		return false, nil
	}
	if err := os.Rename(oldDir, newDir); err != nil {
		return false, err
	}
	return true, nil
}
