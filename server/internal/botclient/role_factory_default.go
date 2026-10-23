//go:build !botresearch

package botclient

import (
	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
)

func verifyInstalledRole(botbehavior.PreviewFacts, botcontrol.PreviewBinding) error {
	return botcontrol.ErrPreviewIncompatible
}

func NewRoleOffline(string, string, string, botbehavior.PreviewDescriptor, botcontrol.PreviewBinding) (*OfflineController, error) {
	return nil, botcontrol.ErrPreviewIncompatible
}

func (*OfflineController) ActivatedRole(botcontrol.PreviewBinding) (RoleActivation, error) {
	return RoleActivation{}, botcontrol.ErrPreviewIncompatible
}
