//go:build botresearch && integration

package botclient

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
)

// Exact accepted E7 full state/value-copy scope, exposed only for the tagged
// passive capture adapter. No restore, setter, policy evaluation or clock call.
func researchFullStateValue(t *testing.T, v reflect.Value) any {
	t.Helper()
	switch v.Kind() {
	case reflect.Struct:
		out := map[string]any{}
		for i := 0; i < v.NumField(); i++ {
			// Ordinary catalog execution is outside the frozen research state.
			if v.Type() == reflect.TypeFor[botbehavior.AdaptiveMemory]() && v.Type().Field(i).Name == "ordinary" {
				continue
			}
			if !v.Field(i).CanInterface() {
				t.Fatalf("unexported memory %s", v.Type().Field(i).Name)
			}
			out[v.Type().Field(i).Name] = researchFullStateValue(t, v.Field(i))
		}
		return out
	case reflect.Array, reflect.Slice:
		out := make([]any, v.Len())
		for i := range out {
			out[i] = researchFullStateValue(t, v.Index(i))
		}
		return out
	case reflect.Map:
		out := map[string]any{}
		for _, k := range v.MapKeys() {
			out[fmt.Sprint(k.Interface())] = researchFullStateValue(t, v.MapIndex(k))
		}
		return out
	case reflect.Interface, reflect.Pointer:
		if v.IsNil() {
			return nil
		}
		return researchFullStateValue(t, v.Elem())
	case reflect.Invalid:
		return nil
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		t.Fatalf("unsupported passive capture kind %s", v.Kind())
		return nil
	default:
		return v.Interface()
	}
}
func ResearchFullControllerState(t *testing.T, c *OfflineController) map[string]any {
	p := c.control
	return map[string]any{"memory": researchFullStateValue(t, reflect.ValueOf(p.memory)), "adaptiveMemory": researchFullStateValue(t, reflect.ValueOf(p.adaptiveMemory)), "basic_rng": p.memory.RandomState, "adaptive_rng": p.adaptiveMemory.RandomState, "cursor": p.cursor, "lastSequence": p.lastSequence, "lastAtUS": p.lastAtUS, "epoch": p.epoch, "previousDirection": p.previousDirection, "resetHeld": p.resetHeld, "lastDecisionNS": p.lastDecision.UnixNano()}
}

// Exact activePairPlan typed copy; no field is fed back into the controller.
func ResearchFullPlannedState(t *testing.T, p PlannedFrame) json.RawMessage {
	t.Helper()
	v := researchFullStateValue(t, reflect.ValueOf(p)).(map[string]any)
	q := v["Adaptive"].(map[string]any)["Potential"].(map[string]any)
	delete(q, "ResolverApplied")
	delete(q, "ResolverNeutral")
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
