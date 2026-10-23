package botclient

import (
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"runtime/debug"
)

type RoleActivation struct {
	Requested                 botcontrol.PreviewBinding `json:"requested"`
	ActivatedRoleID           string                    `json:"activated_role_id"`
	ActivatedDefinitionID     string                    `json:"activated_definition_id"`
	ActivatedDefinitionSHA    string                    `json:"activated_definition_sha256"`
	ActivatedGeneViewSHA      string                    `json:"activated_gene_view_sha256,omitempty"`
	ActivatedAdmissionVersion string                    `json:"activated_admission_version,omitempty"`
	ActivatedSafetyVersion    string                    `json:"activated_safety_version,omitempty"`
	ActivatedDescriptorSHA    string                    `json:"activated_descriptor_sha256"`
	ActivatedRulesID          string                    `json:"activated_rules_id"`
	ActivatedServerBuild      string                    `json:"activated_server_build"`
	ActivatedEngineContract   string                    `json:"activated_engine_contract"`
	ClientBuild               map[string]string         `json:"client_build"`
}

// RoleCounters are connection-scoped measured decisions, not match outcomes.
// Add inspects POD diagnostics only; encoding/writing happens after the pump.
type RoleCounters struct {
	SafetyCounterVersion                                            int `json:"safety_counter_version,omitempty"`
	Frames, Decisions, ResolverApplied, ResolverNeutral, BudgetWait int
	V2EntryCalls, V1Delegations                                     int
	SpiralTransitTriggers, SpiralTransitApplied                     int
	ResidualRequests, HeadEvals, HeadBypass                         [3]int
}

func (totals *RoleCounters) Add(frame PlannedFrame) {
	totals.SafetyCounterVersion = 1
	totals.Frames++
	if !frame.Decided {
		return
	}
	totals.Decisions++
	if frame.Adaptive.SpiralTransitTrigger {
		totals.SpiralTransitTriggers++
	}
	if frame.Adaptive.SpiralTransitApplied {
		totals.SpiralTransitApplied++
	}
	p := frame.Adaptive.Potential
	totals.ResolverApplied += p.ResolverApplied
	totals.ResolverNeutral += p.ResolverNeutral
	totals.BudgetWait += p.BudgetWait
	totals.V2EntryCalls += p.Nonlinear.V2EntryCalls
	totals.V1Delegations += p.Nonlinear.V1Delegations
	for i := range 3 {
		totals.ResidualRequests[i] += p.Nonlinear.ResidualRequests[i]
		totals.HeadEvals[i] += p.Nonlinear.HeadEvals[i]
		totals.HeadBypass[i] += p.Nonlinear.HeadBypass[i]
	}
}

func roleClientBuild() map[string]string {
	result := map[string]string{}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, value := range info.Settings {
			if value.Key == "vcs.revision" || value.Key == "vcs.modified" || value.Key == "-tags" {
				result[value.Key] = value.Value
			}
		}
	}
	return result
}

// InstalledRuntimeSafetyVersion returns actual detached controller facts.
func (controller *OfflineController) InstalledRuntimeSafetyVersion() (string, error) {
	if controller == nil || controller.control == nil || controller.control.previewFacts == nil {
		return "", ErrOfflineFrame
	}
	return controller.control.previewFacts.InstalledSafetyVersion()
}

// ValidSafetyCounts checks measured scheduler decisions, never head-call counts.
// Only explicitly legacy artifacts may omit this new descriptive counter schema.
func (totals RoleCounters) ValidSafetyCounts(installedVersion string, requireVersioned bool) bool {
	if installedVersion != botcontrol.SafetyLegacy && installedVersion != botcontrol.SafetySpiralTransit {
		return false
	}
	if totals.SafetyCounterVersion < 0 || totals.SafetyCounterVersion > 1 || requireVersioned && totals.SafetyCounterVersion != 1 {
		return false
	}
	if requireVersioned && (totals.Frames <= 0 || totals.Decisions <= 0) {
		return false
	}
	if totals.Frames < 0 || totals.Decisions < 0 || totals.Decisions > totals.Frames || totals.SpiralTransitTriggers < 0 || totals.SpiralTransitApplied < 0 || totals.SpiralTransitApplied > totals.SpiralTransitTriggers || totals.SpiralTransitTriggers > totals.Decisions {
		return false
	}
	if (totals.SafetyCounterVersion == 0 || installedVersion == botcontrol.SafetyLegacy) && (totals.SpiralTransitTriggers != 0 || totals.SpiralTransitApplied != 0) {
		return false
	}
	return true
}
