package app

import (
	"fmt"

	"github.com/dev0hq/dev0/internal/config"
)

// ListServicePresets returns the opt-in service manifests available to install into services.d/.
func (api *ServicesAPI) ListServicePresets() []config.ServiceManifest {
	return config.ServicePresets()
}

// InstallServicePreset writes services.d/<id>.json for an opt-in preset and reloads service manifests
// so the newly installed service appears immediately.
func (api *ServicesAPI) InstallServicePreset(id string) (config.ServiceManifest, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return config.ServiceManifest{}, err
	}
	mf, err := config.InstallServicePreset(deps.Paths.ServicesDir, id)
	if err != nil {
		return config.ServiceManifest{}, err
	}
	if err := api.m.ReloadManifests(); err != nil {
		return config.ServiceManifest{}, err
	}
	deps.Log("services", "ok", fmt.Sprintf("installed preset %s (%s)", mf.ID, mf.Name))
	if deps.OnServiceStateChanged != nil {
		deps.OnServiceStateChanged()
	}
	return mf, nil
}
