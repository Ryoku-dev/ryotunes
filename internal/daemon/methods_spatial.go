package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/spatial"
)

const (
	spatialStateKey     = "spatial_json"
	spatialPresetsKey   = "spatial_presets_json"
	spatialStateVersion = 1
)

type spatialPlayer interface {
	SetSpatial(model.Spatial) error
	Spatial() model.Spatial
}

type persistedSpatial struct {
	Version int           `json:"version"`
	Active  model.Spatial `json:"active"`
}

type persistedSpatialPresets struct {
	Version int                   `json:"version"`
	Presets []model.SpatialPreset `json:"presets,omitempty"`
}

func init() {
	register(protocol.MethodGetSpatial, typed(getSpatial))
	register(protocol.MethodSetSpatial, typed(setSpatial))
	register(protocol.MethodListSpatialPresets, typed(listSpatialPresets))
	register(protocol.MethodSaveSpatialPreset, typed(saveSpatialPreset))
	register(protocol.MethodDeleteSpatialPreset, typed(deleteSpatialPreset))
}

func (a *App) restoreSpatial() error {
	a.spatialMu.Lock()
	defer a.spatialMu.Unlock()
	active := spatial.Default()
	var presets []model.SpatialPreset
	a.spatialActiveBlocked = false
	a.spatialPresetsBlocked = false
	if a.spatialStore != nil {
		if raw, ok := a.spatialStore.Get(spatialStateKey); ok {
			var state persistedSpatial
			if err := json.Unmarshal([]byte(raw), &state); err != nil || state.Version != spatialStateVersion {
				a.spatialActiveBlocked = true
				if a.Log != nil {
					a.Log.Warn("leaving unsupported spatial state untouched", "error", err, "version", state.Version)
				}
			} else {
				active = spatial.Normalize(state.Active)
			}
		}
		if raw, ok := a.spatialStore.Get(spatialPresetsKey); ok {
			var state persistedSpatialPresets
			if err := json.Unmarshal([]byte(raw), &state); err != nil || state.Version != spatialStateVersion {
				a.spatialPresetsBlocked = true
				if a.Log != nil {
					a.Log.Warn("leaving unsupported spatial presets untouched", "error", err, "version", state.Version)
				}
			} else {
				presets = normalizeSpatialPresets(state.Presets)
			}
		}
	}
	if a.spatialPlayer == nil {
		return fmt.Errorf("spatial player is unavailable")
	}
	if err := a.spatialPlayer.SetSpatial(active); err != nil {
		return fmt.Errorf("restore spatial placement: %w", err)
	}
	a.spatialPresets = presets
	return nil
}

func getSpatial(_ context.Context, a *App, _ protocol.Null) (model.Spatial, error) {
	if a.spatialPlayer == nil {
		return model.Spatial{}, fmt.Errorf("spatial player is unavailable")
	}
	return a.spatialPlayer.Spatial(), nil
}

func setSpatial(_ context.Context, a *App, requested model.Spatial) (model.Spatial, error) {
	a.spatialMu.Lock()
	accepted := spatial.Normalize(requested)
	previous := a.spatialPlayer.Spatial()
	if err := a.spatialPlayer.SetSpatial(accepted); err != nil {
		a.spatialMu.Unlock()
		return model.Spatial{}, err
	}
	if err := a.persistSpatialActiveLocked(accepted); err != nil {
		rollbackErr := a.spatialPlayer.SetSpatial(previous)
		a.spatialMu.Unlock()
		if rollbackErr != nil {
			return model.Spatial{}, fmt.Errorf("persist spatial placement: %w; rollback failed: %v", err, rollbackErr)
		}
		return model.Spatial{}, err
	}
	a.spatialMu.Unlock()
	a.emitSpatial(accepted)
	return accepted, nil
}

func listSpatialPresets(_ context.Context, a *App, _ protocol.Null) ([]model.SpatialPreset, error) {
	a.spatialMu.Lock()
	presets := combinedSpatialPresets(a.spatialPresets)
	a.spatialMu.Unlock()
	return presets, nil
}

func saveSpatialPreset(_ context.Context, a *App, params protocol.SpatialPresetParams) ([]model.SpatialPreset, error) {
	name := strings.TrimSpace(params.Name)
	if err := validateSpatialPresetName(name); err != nil {
		return nil, err
	}
	a.spatialMu.Lock()
	previous := a.spatialPlayer.Spatial()
	active := spatial.Normalize(previous)
	active.Preset = name
	preset := spatial.PresetFromStage(name, active)
	next := upsertSpatialPreset(a.spatialPresets, preset)
	if err := a.spatialPlayer.SetSpatial(active); err != nil {
		a.spatialMu.Unlock()
		return nil, err
	}
	if err := a.persistSpatialBothLocked(active, next); err != nil {
		rollbackErr := a.spatialPlayer.SetSpatial(previous)
		a.spatialMu.Unlock()
		if rollbackErr != nil {
			return nil, fmt.Errorf("persist spatial preset: %w; rollback failed: %v", err, rollbackErr)
		}
		return nil, err
	}
	a.spatialPresets = next
	presets := combinedSpatialPresets(next)
	a.spatialMu.Unlock()
	a.emitSpatial(active)
	return presets, nil
}

func deleteSpatialPreset(_ context.Context, a *App, params protocol.SpatialPresetParams) ([]model.SpatialPreset, error) {
	name := strings.TrimSpace(params.Name)
	if err := validateSpatialPresetName(name); err != nil {
		return nil, err
	}
	a.spatialMu.Lock()
	index := spatialPresetIndex(a.spatialPresets, name)
	if index < 0 {
		a.spatialMu.Unlock()
		return nil, fmt.Errorf("Spatial preset %q was not found.", name)
	}
	next := make([]model.SpatialPreset, 0, len(a.spatialPresets)-1)
	next = append(next, a.spatialPresets[:index]...)
	next = append(next, a.spatialPresets[index+1:]...)
	previous := a.spatialPlayer.Spatial()
	active := previous
	changed := strings.EqualFold(active.Preset, name)
	if changed {
		active.Preset = ""
		if err := a.spatialPlayer.SetSpatial(active); err != nil {
			a.spatialMu.Unlock()
			return nil, err
		}
	}
	var persistErr error
	if changed {
		persistErr = a.persistSpatialBothLocked(active, next)
	} else {
		persistErr = a.persistSpatialPresetsLocked(next)
	}
	if persistErr != nil {
		var rollbackErr error
		if changed {
			rollbackErr = a.spatialPlayer.SetSpatial(previous)
		}
		a.spatialMu.Unlock()
		if rollbackErr != nil {
			if a.Log != nil {
				a.Log.Error("spatial delete rollback failed", "error", rollbackErr)
			}
			return nil, fmt.Errorf("persist spatial preset deletion: %w; rollback failed: %v", persistErr, rollbackErr)
		}
		return nil, persistErr
	}
	a.spatialPresets = next
	presets := combinedSpatialPresets(next)
	a.spatialMu.Unlock()
	if changed {
		a.emitSpatial(active)
	}
	return presets, nil
}

func (a *App) persistSpatialActiveLocked(active model.Spatial) error {
	if a.spatialStore == nil {
		return fmt.Errorf("spatial store is unavailable")
	}
	if a.spatialActiveBlocked {
		return fmt.Errorf("Stored spatial data is unsupported and was left untouched.")
	}
	state := persistedSpatial{Version: spatialStateVersion, Active: spatial.Normalize(active)}
	encoded, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("encode spatial placement: %w", err)
	}
	if err := a.spatialStore.Set(spatialStateKey, string(encoded)); err != nil {
		return fmt.Errorf("persist spatial placement: %w", err)
	}
	return nil
}

func (a *App) persistSpatialPresetsLocked(presets []model.SpatialPreset) error {
	if a.spatialStore == nil {
		return fmt.Errorf("spatial store is unavailable")
	}
	if a.spatialPresetsBlocked {
		return fmt.Errorf("Stored spatial preset data is unsupported and was left untouched.")
	}
	state := persistedSpatialPresets{Version: spatialStateVersion, Presets: normalizeSpatialPresets(presets)}
	encoded, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("encode spatial presets: %w", err)
	}
	if err := a.spatialStore.Set(spatialPresetsKey, string(encoded)); err != nil {
		return fmt.Errorf("persist spatial presets: %w", err)
	}
	return nil
}

func (a *App) persistSpatialBothLocked(active model.Spatial, presets []model.SpatialPreset) error {
	if a.spatialStore == nil {
		return fmt.Errorf("spatial store is unavailable")
	}
	if a.spatialActiveBlocked || a.spatialPresetsBlocked {
		if a.spatialActiveBlocked {
			return fmt.Errorf("Stored spatial data is unsupported and was left untouched.")
		}
		return fmt.Errorf("Stored spatial preset data is unsupported and was left untouched.")
	}
	oldPresets, hadPresets := a.spatialStore.Get(spatialPresetsKey)
	if err := a.persistSpatialPresetsLocked(presets); err != nil {
		return err
	}
	if err := a.persistSpatialActiveLocked(active); err != nil {
		var rollbackErr error
		if hadPresets {
			rollbackErr = a.spatialStore.Set(spatialPresetsKey, oldPresets)
		} else {
			rollbackErr = a.spatialStore.Delete(spatialPresetsKey)
		}
		if rollbackErr != nil && a.Log != nil {
			a.Log.Error("spatial preset persistence rollback failed", "error", rollbackErr)
		}
		return err
	}
	return nil
}

func (a *App) emitSpatial(value model.Spatial) {
	if a.Bus != nil {
		a.Bus.Emit(protocol.EventSpatial, value)
	}
}

func validateSpatialPresetName(name string) error {
	if name == "" {
		return fmt.Errorf("Spatial preset name cannot be empty.")
	}
	if spatial.IsBuiltin(name) {
		return fmt.Errorf("Spatial preset %q is built in and cannot be changed.", name)
	}
	return nil
}

func normalizeSpatialPresets(in []model.SpatialPreset) []model.SpatialPreset {
	out := make([]model.SpatialPreset, 0, len(in))
	for _, raw := range in {
		name := strings.TrimSpace(raw.Name)
		if validateSpatialPresetName(name) != nil {
			continue
		}
		normalized := spatial.PresetStage(raw, false)
		preset := model.SpatialPreset{
			Name: name, X: normalized.X, Depth: normalized.Depth,
			Split: normalized.Split, Low: normalized.Low, Mid: normalized.Mid, High: normalized.High,
		}
		out = upsertSpatialPreset(out, preset)
	}
	return out
}

func upsertSpatialPreset(presets []model.SpatialPreset, preset model.SpatialPreset) []model.SpatialPreset {
	out := append([]model.SpatialPreset(nil), presets...)
	if index := spatialPresetIndex(out, preset.Name); index >= 0 {
		out[index] = preset
		return out
	}
	return append(out, preset)
}

func spatialPresetIndex(presets []model.SpatialPreset, name string) int {
	for index := range presets {
		if strings.EqualFold(presets[index].Name, name) {
			return index
		}
	}
	return -1
}

func combinedSpatialPresets(users []model.SpatialPreset) []model.SpatialPreset {
	builtins := spatial.Builtins()
	out := make([]model.SpatialPreset, 0, len(builtins)+len(users))
	out = append(out, builtins...)
	out = append(out, users...)
	return out
}
