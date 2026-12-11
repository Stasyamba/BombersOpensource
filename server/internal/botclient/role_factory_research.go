//go:build botresearch

package botclient

import (
	"runtime/debug"
	"strings"

	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
)

func (controller *OfflineController) ActivatedRole(binding botcontrol.PreviewBinding) (RoleActivation, error) {
	if controller == nil || controller.control == nil || controller.control.previewFacts == nil || verifyInstalledRole(*controller.control.previewFacts, binding) != nil {
		return RoleActivation{}, botcontrol.ErrPreviewIncompatible
	}
	profile, err := botbehavior.NewUtilityProfile(controller.control.previewFacts.UtilityProfile().Definition())
	if err != nil {
		return RoleActivation{}, botcontrol.ErrPreviewIncompatible
	}
	id := profile.ID()
	actualView, actualVersion := "", ""
	actualSafety, safetyErr := controller.control.previewFacts.InstalledSafetyVersion()
	if safetyErr != nil || actualSafety != botcontrol.EffectiveSafetyVersion(binding.SafetyVersion) {
		return RoleActivation{}, botcontrol.ErrPreviewIncompatible
	}
	if binding.RoleKind == botcontrol.RolePotentialV2 {
		_, actual, err := controller.control.previewFacts.InstalledPotentialDefinition()
		if err != nil {
			return RoleActivation{}, err
		}
		id = actual
		view, version, err := controller.control.previewFacts.InstalledRoleAdmission()
		actualView, actualVersion = view, version
		if err != nil || view != binding.GeneViewSHA || version != binding.RoleAdmissionVersion {
			return RoleActivation{}, botcontrol.ErrPreviewIncompatible
		}
	}
	sha := strings.TrimPrefix(strings.TrimPrefix(id, "potential-sha256:"), "utility-sha256:")
	descriptor, rules, build, engine, err := controller.control.previewFacts.InstalledPublicIdentity()
	if err != nil || descriptor != binding.DescriptorSHA || rules != binding.RulesID || build != binding.ServerBuild || engine != binding.EngineContract {
		return RoleActivation{}, botcontrol.ErrPreviewIncompatible
	}
	return RoleActivation{Requested: binding, ActivatedRoleID: botcontrol.RoleIdentity(binding.RoleKind, id), ActivatedDefinitionID: id, ActivatedDefinitionSHA: sha, ActivatedGeneViewSHA: actualView, ActivatedAdmissionVersion: actualVersion, ActivatedSafetyVersion: actualSafety, ActivatedDescriptorSHA: descriptor, ActivatedRulesID: rules, ActivatedServerBuild: build, ActivatedEngineContract: engine, ClientBuild: roleClientBuild()}, nil
}

func verifyInstalledRole(facts botbehavior.PreviewFacts, binding botcontrol.PreviewBinding) error {
	safety, safetyErr := facts.InstalledSafetyVersion()
	if safetyErr != nil || safety != botcontrol.EffectiveSafetyVersion(binding.SafetyVersion) {
		return botcontrol.ErrPreviewIncompatible
	}
	if !binding.ValidFor(binding.Policy) {
		return botcontrol.ErrPreviewIncompatible
	}
	descriptor, rules, build, engine, err := facts.InstalledPublicIdentity()
	if err != nil || descriptor != binding.DescriptorSHA || rules != binding.RulesID || build != binding.ServerBuild || engine != binding.EngineContract {
		return botcontrol.ErrPreviewIncompatible
	}
	if binding.RoleKind == botcontrol.RolePotentialV2 {
		_, id, err := facts.InstalledPotentialDefinition()
		view, version, viewErr := facts.InstalledRoleAdmission()
		if err != nil || id != binding.PotentialID || viewErr != nil || view != binding.GeneViewSHA || version != binding.RoleAdmissionVersion {
			return botcontrol.ErrPreviewIncompatible
		}
		base, err := botbehavior.NewUtilityProfile(botbehavior.StandardArbitrationUtilityDefinition())
		actual, actualErr := botbehavior.NewUtilityProfile(facts.UtilityProfile().Definition())
		if err != nil || actualErr != nil || actual.ID() != base.ID() {
			return botcontrol.ErrPreviewIncompatible
		}
		return nil
	}
	profile, err := botbehavior.NewUtilityProfile(facts.UtilityProfile().Definition())
	if err != nil || profile.ID() != botbehavior.CanonicalBasicUtilityID || binding.UtilityID != profile.ID() {
		return botcontrol.ErrPreviewIncompatible
	}
	return nil
}

// NewRoleOffline is also the ordinary synthetic account's public-WS controller.
// It reuses playControl/facts, never an alternate strategy or connection pump.
func NewRoleOffline(profileID, matchID, nickname string, descriptor botbehavior.PreviewDescriptor, binding botcontrol.PreviewBinding) (*OfflineController, error) {
	if profileID == "" || matchID == "" || nickname == "" {
		return nil, ErrOfflineFrame
	}
	registry, err := botbehavior.NewRolePreviewRegistryBound(descriptor, binding.ServerBuild, binding.PairAdmissionSHA)
	if err != nil {
		return nil, err
	}
	facts, err := registry.Resolve(binding)
	if err != nil || verifyInstalledRole(facts, binding) != nil {
		return nil, botcontrol.ErrPreviewIncompatible
	}
	control := newPlayControl(botcontrol.Assignment{ProfileID: profileID, MatchID: matchID, Behavior: binding.Policy, Preview: &binding})
	control.previewFacts = &facts
	control.resetForConnection()
	return &OfflineController{control: control, self: nickname}, nil
}

// InstalledPotentialPolicy is a detached bootstrap/testing accessor, not an
// observation or configurable input to a decision. It reconstructs actual facts.
func (controller *OfflineController) InstalledPotentialPolicy() (botbehavior.PotentialNonlinearDefinition, string, error) {
	if controller == nil || controller.control == nil || controller.control.previewFacts == nil {
		return botbehavior.PotentialNonlinearDefinition{}, "", botcontrol.ErrPreviewIncompatible
	}
	return controller.control.previewFacts.InstalledPotentialDefinition()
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
