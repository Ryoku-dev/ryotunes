package daemon

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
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
	requested := model.Spatial{
		Enabled: true, X: 9, Depth: -2, Preset: " Mine ", Split: true,
		Low:  model.SpatialPoint{X: 9, Depth: -9},
		Mid:  model.SpatialPoint{X: 0, Depth: .1},
		High: model.SpatialPoint{X: -.2, Depth: .8},
	}
	params, err := json.Marshal(requested)
	if err != nil {
		t.Fatal(err)
	}
	result, rpcErr := app.Dispatch(context.Background(), protocol.MethodSetSpatial, params)
	if rpcErr != nil {
		t.Fatal(rpcErr)
	}
	accepted := result.(model.Spatial)
	if accepted.X != model.SpatialMaxX || accepted.Depth != model.SpatialMinDepth || accepted.Preset != "Mine" || !accepted.Split {
		t.Fatalf("accepted = %#v", accepted)
	}
	if accepted.Low != (model.SpatialPoint{X: 1, Depth: -1}) || accepted.Mid != (model.SpatialPoint{X: 0, Depth: .1}) ||
		accepted.High != (model.SpatialPoint{X: -.2, Depth: .8}) {
		t.Fatalf("accepted bands = %#v", accepted)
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
	engine := &fakeSpatialPlayer{value: model.Spatial{
		Enabled: true, X: -.35, Depth: -.3, Split: true,
		Low:  model.SpatialPoint{X: -.35, Depth: -.3},
		Mid:  model.SpatialPoint{X: 0, Depth: .1},
		High: model.SpatialPoint{X: .4, Depth: .45},
	}}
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
	saved := presets[len(presets)-1]
	if len(presets) != len(spatial.Builtins())+1 || saved.Name != "Desk" || saved.X != -.35 ||
		saved.Depth != -.3 || !saved.Split || saved.Low != engine.Spatial().Low ||
		saved.Mid != engine.Spatial().Mid || saved.High != engine.Spatial().High {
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
	restartedPresets := &fakeSpatialPlayer{}
	restarted := &App{spatialPlayer: restartedPresets, spatialStore: kv}
	if err := restarted.restoreSpatial(); err != nil {
		t.Fatal(err)
	}
	listed, err := listSpatialPresets(context.Background(), restarted, protocol.Null{})
	if err != nil {
		t.Fatal(err)
	}
	if got := listed[len(listed)-1]; got.Name != "Desk" || !got.Split || got.Low != saved.Low || got.High != saved.High {
		t.Fatalf("restored preset = %#v", got)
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

func TestSpatialLegacyDistanceLoadsAndPersistsAsDepth(t *testing.T) {
	kv := provider.MapKV{
		spatialStateKey:   `{"version":1,"active":{"enabled":true,"x":-0.25,"distance":0.4,"preset":"Left stage"}}`,
		spatialPresetsKey: `{"version":1,"presets":[{"name":"Old chair","x":0.5,"distance":0.25}]}`,
	}
	engine := &fakeSpatialPlayer{}
	app := &App{spatialPlayer: engine, spatialStore: kv}
	if err := app.restoreSpatial(); err != nil {
		t.Fatal(err)
	}
	restored := engine.Spatial()
	if restored.X != -.25 || restored.Depth != .4 || restored.Preset != "Left stage" || restored.Split {
		t.Fatalf("legacy active = %#v", restored)
	}
	presets, err := listSpatialPresets(context.Background(), app, protocol.Null{})
	if err != nil {
		t.Fatal(err)
	}
	old := presets[len(presets)-1]
	if old.Name != "Old chair" || old.X != .5 || old.Depth != .25 || old.Split {
		t.Fatalf("legacy preset = %#v", old)
	}
	// the next save writes the signed depth form and leaves no distance field
	if _, err := setSpatial(context.Background(), app, restored); err != nil {
		t.Fatal(err)
	}
	if raw := kv[spatialStateKey]; !strings.Contains(raw, `"depth":0.4`) || strings.Contains(raw, "distance") {
		t.Fatalf("persisted active = %s", raw)
	}
	if _, err := saveSpatialPreset(context.Background(), app, protocol.SpatialPresetParams{Name: "Desk"}); err != nil {
		t.Fatal(err)
	}
	if raw := kv[spatialPresetsKey]; strings.Contains(raw, "distance") || !strings.Contains(raw, `"depth":0.4`) {
		t.Fatalf("persisted presets = %s", raw)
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
