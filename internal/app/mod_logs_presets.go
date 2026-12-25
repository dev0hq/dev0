package app

import (
	"fmt"

	"github.com/dev0hq/dev0/internal/store"
)

// LogFilterPreset aliases store.LogFilterPreset to keep the existing Wails/JSON contract unchanged.
type LogFilterPreset = store.LogFilterPreset

// ListLogFilterPresets returns all saved log filter presets ordered by name.
func (api *LogsAPI) ListLogFilterPresets() ([]LogFilterPreset, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return []LogFilterPreset{}, nil
	}
	return deps.DB.ListLogFilterPresets()
}

// SaveLogFilterPreset inserts or updates a saved log filter preset in SQLite.
func (api *LogsAPI) SaveLogFilterPreset(p LogFilterPreset) (LogFilterPreset, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return LogFilterPreset{}, err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return LogFilterPreset{}, fmt.Errorf("database unavailable")
	}
	return deps.DB.SaveLogFilterPreset(p)
}

// DeleteLogFilterPreset removes a saved log filter preset by ID.
func (api *LogsAPI) DeleteLogFilterPreset(id string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return nil
	}
	return deps.DB.DeleteLogFilterPreset(id)
}
