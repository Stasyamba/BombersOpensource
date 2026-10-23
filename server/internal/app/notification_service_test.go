package app

import (
	"encoding/json"
	"testing"

	outboxstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/outbox"
	"github.com/google/uuid"
)

func TestNotificationPayloadWhitelist(t *testing.T) {
	if !safePurchase(purchasePayload{Kind: "item", Code: "small-medkit"}) || safePurchase(purchasePayload{Kind: "character_selection", Code: "joe"}) || safePurchase(purchasePayload{Kind: "item", Code: "<raw>"}) {
		t.Fatal("purchase whitelist accepted an unsupported payload")
	}
	matchID := uuid.NewString()
	if !safeResult(resultPayload{MatchID: matchID, State: "finished"}, "match.finished") || safeResult(resultPayload{MatchID: matchID, State: "canceled"}, "match.finished") {
		t.Fatal("terminal payload whitelist accepted an inconsistent state")
	}
	normalized, valid := normalizedResultPayload(resultPayload{MatchID: "urn:uuid:" + matchID, State: "finished"}, "match.finished")
	if !valid || normalized.MatchID != matchID {
		t.Fatalf("noncanonical result UUID=%+v valid=%v", normalized, valid)
	}
}

func TestNotificationViews_UnsupportedPayloadNeverLeaksRawJSON(t *testing.T) {
	owner := &NotificationService{}
	values, err := owner.notificationViews(t.Context(), "profile", []outboxstore.Event{{ID: uuid.NewString(), ProfileVersion: 3, Type: "profile.purchase.applied", Payload: json.RawMessage(`{"kind":"item","code":"<script>"}`)}})
	if err != nil || len(values) != 1 || values[0].Type != "unavailable" || values[0].Purchase != nil || values[0].Result != nil {
		t.Fatalf("notification=%+v err=%v", values, err)
	}
}
