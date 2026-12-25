package daemon

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/bus"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/provider"
	"github.com/ryoku-dev/ryotunes/internal/spatial"
)

type fakeSpatialPlayer struct {
	value model.Spatial
	err   error
}

func (player *fakeSpatialPlayer) SetSpatial(value model.Spatial) error {
	if player.err != nil {
		return player.err
	}
	player.value = spatial.Normalize(value)
	return nil
}

func (player *fakeSpatialPlayer) Spatial() model.Spatial { return player.value }

func TestSpatialSetEventAndPersistenceRoundTrip(t *testing.T) {
	kv := provider.MapKV{}
	engine := &fakeSpatialPlayer{value: spatial.Default()}
	app := &App{spatialPlayer: engine, spatialStore: kv, Bus: &bus.Fanout{}}
	var event model.Spatial
	app.Bus.Attach(bus.SinkFunc(func(name string, value any) {
		if name == protocol.EventSpatial {
			event = value.(model.Spatial)
		}
	}))
	requested := model.Spatial{Enabled: true, X: 9, Distance: -2, Preset: " Mine "}
	params, err := json.Marshal(requested)
	if err != nil {
		t.Fatal(err)
	}
	result, rpcErr := app.Dispatch(context.Background(), protocol.MethodSetSpatial, params)
	if rpcErr != nil {
		t.Fatal(rpcErr)
	}
	accepted := result.(model.Spatial)
	if accepted.X != model.SpatialMaxX || accepted.Distance != model.SpatialMinDistance || accepted.Preset != "Mine" {
		t.Fatalf("accepted = %#v", accepted)
	}
	if !reflect.DeepEqual(event, accepted) {
		t.Fatalf("event = %#v, accepted = %#v", event, accepted)
	}
	if _, ok := kv[spatialStateKey]; !ok {
		t.Fatal("spatial state was not persisted")
	}

	restartedEngine := &fakeSpatialPlayer{}
	restarted := &App{spatialPlayer: restartedEngine, spatialStore: kv}
	if err := restarted.restoreSpatial(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(restartedEngine.Spatial(), accepted) {
		t.Fatalf("restored = %#v, want %#v", restartedEngine.Spatial(), accepted)
	}
}

func TestSpatialPresetSaveDeleteRules(t *testing.T) {
	kv := provider.MapKV{}
	engine := &fakeSpatialPlayer{value: model.Spatial{Enabled: true, X: -.35, Distance: .3}}
	app := &App{spatialPlayer: engine, spatialStore: kv, Bus: &bus.Fanout{}}
	var event model.Spatial
	app.Bus.Attach(bus.SinkFunc(func(name string, value any) {
		if name == protocol.EventSpatial {
			event = value.(model.Spatial)
		}
	}))

	presets, err := saveSpatialPreset(context.Background(), app, protocol.SpatialPresetParams{Name: "Desk"})
	if err != nil {
		t.Fatal(err)
	}
	if len(presets) != len(spatial.Builtins())+1 || presets[len(presets)-1].Name != "Desk" || presets[len(presets)-1].X != -.35 {
		t.Fatalf("presets = %#v", presets)
	}
	if engine.Spatial().Preset != "Desk" || event.Preset != "Desk" {
		t.Fatalf("active=%#v event=%#v", engine.Spatial(), event)
	}
	if _, ok := kv[spatialStateKey]; !ok {
		t.Fatal("active spatial state was not persisted")
	}
	if _, ok := kv[spatialPresetsKey]; !ok {
		t.Fatal("spatial preset catalogue was not persisted separately")
	}
	if _, err := saveSpatialPreset(context.Background(), app, protocol.SpatialPresetParams{Name: "studio"}); err == nil {
		t.Fatal("built-in spatial preset was replaced")
	}
	if _, err := deleteSpatialPreset(context.Background(), app, protocol.SpatialPresetParams{Name: "Studio"}); err == nil {
		t.Fatal("built-in spatial preset was deleted")
	}
	presets, err = deleteSpatialPreset(context.Background(), app, protocol.SpatialPresetParams{Name: "desk"})
	if err != nil {
		t.Fatal(err)
	}
	if len(presets) != len(spatial.Builtins()) {
		t.Fatalf("presets after delete = %d", len(presets))
	}
	if engine.Spatial().Preset != "" || event.Preset != "" {
		t.Fatalf("deleting the active preset left its name: active=%#v event=%#v", engine.Spatial(), event)
	}
	if _, err := deleteSpatialPreset(context.Background(), app, protocol.SpatialPresetParams{Name: "Desk"}); err == nil {
		t.Fatal("missing spatial preset deletion succeeded")
	}
}

func TestSpatialLeavesUnsupportedPersistenceUntouched(t *testing.T) {
	activeRaw := `{"version":2,"active":{"enabled":true}}`
	presetsRaw := `{"version":99,"presets":[{"name":"Future"}]}`
	kv := provider.MapKV{spatialStateKey: activeRaw, spatialPresetsKey: presetsRaw}
	engine := &fakeSpatialPlayer{}
	app := &App{spatialPlayer: engine, spatialStore: kv}
	if err := app.restoreSpatial(); err != nil {
		t.Fatal(err)
	}
	if engine.Spatial() != spatial.Default() || !app.spatialActiveBlocked || !app.spatialPresetsBlocked {
		t.Fatalf("restored %#v, blocked active=%v presets=%v", engine.Spatial(), app.spatialActiveBlocked, app.spatialPresetsBlocked)
	}
	if _, err := setSpatial(context.Background(), app, model.Spatial{Enabled: true, X: .4}); err == nil {
		t.Fatal("unsupported spatial state was overwritten")
	}
	if _, err := saveSpatialPreset(context.Background(), app, protocol.SpatialPresetParams{Name: "Desk"}); err == nil {
		t.Fatal("unsupported spatial presets were overwritten")
	}
	if kv[spatialStateKey] != activeRaw || kv[spatialPresetsKey] != presetsRaw {
		t.Fatalf("stored spatial data changed: %#v", kv)
	}
}
