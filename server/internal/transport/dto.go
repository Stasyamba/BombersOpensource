package transport

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// LoginRequest, PurchaseRequest, and CharacterRequest are the stable HTTP
// DTOs. Application commands are built only after these complete documents
// have passed structural validation at the transport boundary.
type LoginRequest struct {
	Nickname string `json:"nickname"`
}

type PurchaseRequest struct {
	OperationID          string `json:"operation_id"`
	Kind                 string `json:"kind"`
	Code                 string `json:"code"`
	ColorCode            string `json:"color_code"`
	ExpectedPriceGold    *int64 `json:"expected_price_gold"`
	ExpectedPriceCrystal *int64 `json:"expected_price_crystal"`
}

type CharacterRequest struct {
	OperationID   string `json:"operation_id"`
	CharacterCode string `json:"character_code"`
}

// DecodeJSONBody accepts one complete JSON value, rejects unknown fields, and
// applies the endpoint's body limit before application/session activity.
func DecodeJSONBody(w http.ResponseWriter, r *http.Request, limit int64, destination any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

func DecodeOptionalJSONBody(w http.ResponseWriter, r *http.Request, limit int64, destination any) error {
	err := DecodeJSONBody(w, r, limit, destination)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

type CreateRoomRequest struct {
	Title        string `json:"title"`
	LocationCode string `json:"location_code"`
	Private      bool   `json:"private"`
	Password     string `json:"password"`
	Capacity     int    `json:"capacity"`
}

type QuickRoomRequest struct {
	LocationCode string `json:"location_code"`
	SearchID     string `json:"search_id"`
}

type CancelQuickRequest struct {
	SearchID string `json:"search_id"`
}

type JoinRoomRequest struct {
	RoomID      string `json:"room_id"`
	Password    string `json:"password"`
	InviteToken string `json:"invite_token"`
}

type LeaveRoomRequest struct {
	RoomID  string `json:"room_id,omitempty"`
	MatchID string `json:"match_id,omitempty"`
	Forfeit bool   `json:"forfeit"`
}

type ReadyRequest struct{}

type ArenaRequest struct {
	Code string `json:"arena_code"`
}

type NotificationAckRequest struct {
	IDs []string `json:"ids"`
}
