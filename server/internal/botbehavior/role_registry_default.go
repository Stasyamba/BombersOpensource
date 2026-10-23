//go:build !botresearch

package botbehavior

import "github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"

func roleFacts(PreviewDescriptor, RoleRegistration) (botcontrol.PreviewBinding, PreviewFacts, error) {
	return botcontrol.PreviewBinding{}, PreviewFacts{}, ErrPreviewCompatibility
}
