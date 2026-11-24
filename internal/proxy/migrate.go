package proxy

import (
	"context"
	"fmt"

	"github.com/jnariai/lazysail/internal/docker"
	"github.com/jnariai/lazysail/internal/legacy"
)

// Must match `name:`, the volumes and the image in assets/compose.yaml.
const (
	composeProject = "lazysail"
	DataVolume     = composeProject + "_caddy_data"
	ConfigVolume   = composeProject + "_caddy_config"
	caddyImage     = "caddy:2.10-alpine"
)

// migrateLegacy takes over a proxy started when lazysail was lazydomain:
// the old container is removed (it holds ports 443 and 2019), and its
// volumes are copied into the new ones so the CA that Windows and WSL
// already trust keeps working. The old volumes are left in place until
// uninstall. It does nothing on new installs or once migrated.
func migrateLegacy(ctx context.Context) error {
	oldData := docker.VolumeExists(ctx, legacy.DataVolume)
	oldContainer, _, err := docker.ContainerState(ctx, legacy.ContainerName)
	if err != nil {
		return err
	}
	if !oldData && !oldContainer {
		return nil
	}
	if oldContainer {
		fmt.Printf("Removing the old %s container (its data is kept)…\n", legacy.ContainerName)
		if err := docker.RemoveContainer(ctx, legacy.ContainerName); err != nil {
			return fmt.Errorf("remove %s: %w", legacy.ContainerName, err)
		}
	}
	if !oldData || docker.VolumeExists(ctx, DataVolume) {
		return nil
	}

	fmt.Println("Copying the proxy's CA and config from lazydomain to lazysail (no need to trust it again)…")
	for _, v := range []struct{ from, to, key string }{
		{legacy.DataVolume, DataVolume, "caddy_data"},
		{legacy.ConfigVolume, ConfigVolume, "caddy_config"},
	} {
		if !docker.VolumeExists(ctx, v.from) {
			continue
		}
		// Compose labels, so `docker compose up` adopts the volume as its own.
		if err := docker.VolumeCreate(ctx, v.to,
			"com.docker.compose.project="+composeProject,
			"com.docker.compose.volume="+v.key,
		); err != nil {
			return fmt.Errorf("create volume %s: %w", v.to, err)
		}
		if _, err := docker.RunOnce(ctx,
			"-v", v.from+":/from:ro", "-v", v.to+":/to",
			"--entrypoint", "sh", caddyImage, "-c", "cp -a /from/. /to/",
		); err != nil {
			_ = docker.VolumeRemove(ctx, v.to)
			return fmt.Errorf("copy %s to %s: %w", v.from, v.to, err)
		}
	}
	return nil
}

// purgeLegacy removes what lazydomain left behind: its container and volumes.
func purgeLegacy(ctx context.Context) error {
	if err := docker.RemoveContainer(ctx, legacy.ContainerName); err != nil {
		return err
	}
	return docker.VolumeRemove(ctx, legacy.DataVolume, legacy.ConfigVolume)
}
