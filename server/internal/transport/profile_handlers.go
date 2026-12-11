package transport

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/identity/nickname"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	purchasestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/purchase"
	"github.com/google/uuid"
)

type ProfileHandlers struct {
	service              app.Profile
	disableNicknameLogin bool
}

func NewProfileHandlers(service app.Profile) ProfileHandlers {
	return ProfileHandlers{service: service}
}
func (h ProfileHandlers) Login(w http.ResponseWriter, r *http.Request) {
	if h.disableNicknameLogin {
		failCode(w, http.StatusNotFound, "Вход по нику недоступен.", "nickname_login_disabled")
		return
	}
	var req LoginRequest
	if DecodeJSONBody(w, r, 2048, &req) != nil {
		fail(w, 400, "Введите ник от 2 до 24 символов.")
		return
	}
	result, err := h.service.LoginProfile(r.Context(), req.Nickname)
	if err != nil {
		h.loginError(w, err)
		return
	}
	writeLogin(w, r, result)
}

func writeLogin(w http.ResponseWriter, r *http.Request, result app.LoginResult) {
	path := "/"
	if id := contextID(r); id != "" {
		path = "/c/" + id
	}
	http.SetCookie(w, &http.Cookie{Name: cookieNameFor(r), Value: base64.RawURLEncoding.EncodeToString(result.Token), Path: path, HttpOnly: true, Secure: r.TLS != nil || os.Getenv("BOMBERS_COOKIE_SECURE") == "true", SameSite: http.SameSiteLaxMode, MaxAge: 86400})
	jsonOut(w, http.StatusOK, profileFromSnapshotAt(result.Profile.Snapshot, result.Profile.Levels, result.Profile.At))
}
func (h ProfileHandlers) Catalog(w http.ResponseWriter, _ *http.Request) {
	c := h.service.CatalogProfile()
	items := make([]catalogItemResponse, len(c.Items))
	for index, item := range c.Items {
		items[index] = catalogItemResponse{Item: item, UsesPerTier: catalog.ItemUsesPerTier(item.Code)}
	}
	jsonOut(w, http.StatusOK, catalogResponse{ContentVersion: c.ContentVersion, Locations: c.Locations, Characters: c.Characters, Items: items, Colors: c.Colors, Offers: c.Offers, Maps: c.Maps, Levels: c.Levels, Economy: c.Economy, MatchRewards: c.MatchRewards})
}
func (h ProfileHandlers) Purchase(w http.ResponseWriter, r *http.Request) {
	var req PurchaseRequest
	if DecodeJSONBody(w, r, 2048, &req) != nil || !validOperationID(req.OperationID) {
		fail(w, 400, "Некорректная операция покупки.")
		return
	}
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	out, err := h.service.PurchaseProfile(r.Context(), token, app.PurchaseCommand{OperationID: req.OperationID, Kind: req.Kind, Code: req.Code, ColorCode: req.ColorCode, ExpectedPriceGold: req.ExpectedPriceGold, ExpectedPriceCrystal: req.ExpectedPriceCrystal})
	if err != nil {
		if isSessionFailure(err) {
			sessionError(w, err)
			return
		}
		h.purchaseError(w, err)
		return
	}
	jsonOut(w, http.StatusOK, profileFromSnapshotAt(out.Snapshot, out.Levels, out.At))
}
func (h ProfileHandlers) Character(w http.ResponseWriter, r *http.Request) {
	var req CharacterRequest
	if DecodeJSONBody(w, r, 2048, &req) != nil || !validOperationID(req.OperationID) {
		fail(w, 400, "Некорректная операция выбора.")
		return
	}
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	out, err := h.service.SelectCharacterProfile(r.Context(), token, app.CharacterCommand{OperationID: req.OperationID, Code: req.CharacterCode})
	if err != nil {
		if isSessionFailure(err) {
			sessionError(w, err)
			return
		}
		if errors.Is(err, app.ErrInvalidPurchase) {
			fail(w, 400, "Персонаж не найден.")
			return
		}
		h.purchaseError(w, err)
		return
	}
	jsonOut(w, http.StatusOK, profileFromSnapshotAt(out.Snapshot, out.Levels, out.At))
}

func isSessionFailure(err error) bool {
	var sessionFailure *app.SessionError
	return errors.As(err, &sessionFailure)
}

func credential(r *http.Request) ([]byte, error) {
	c, err := r.Cookie(cookieNameFor(r))
	if err != nil {
		return nil, errSessionCredential
	}
	v, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return nil, errSessionCredential
	}
	return v, nil
}

var errSessionCredential = errors.New("transport: session credential invalid")

func sessionError(w http.ResponseWriter, err error) {
	if errors.Is(err, errSessionCredential) {
		failCode(w, 401, "Войдите по нику.", "session_missing")
		return
	}
	if errors.Is(err, session.ErrExpired) || errors.Is(err, session.ErrOldEpoch) {
		failCode(w, 401, "Войдите по нику.", "session_expired")
		return
	}
	failCode(w, 503, "Сервер восстанавливает соединение с игрой.", "session_unavailable")
}
func (h ProfileHandlers) loginError(w http.ResponseWriter, err error) {
	if errors.Is(err, nickname.ErrInvalidUTF8) || errors.Is(err, nickname.ErrInvalidLength) || errors.Is(err, nickname.ErrInvalidAlphabet) {
		fail(w, 400, "Введите ник от 2 до 24 символов.")
		return
	}
	if errors.Is(err, session.ErrSessionActive) {
		fail(w, 409, "Этот ник уже используется в другой сессии.")
		return
	}
	if errors.Is(err, session.ErrBotAccount) || errors.Is(err, session.ErrExternalAccount) {
		fail(w, http.StatusForbidden, "Имя недоступно для входа.")
		return
	}
	fail(w, 503, "Сервер восстанавливает соединение с игрой.")
}
func (h ProfileHandlers) purchaseError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, app.ErrBusy):
		w.Header().Set("Retry-After", "1")
		fail(w, 503, "Сервер занят, повторите запрос.")
	case errors.Is(err, app.ErrInvalidOffer):
		fail(w, 400, "Набор не найден или цена не указана.")
	case errors.Is(err, app.ErrInvalidPurchase):
		fail(w, 400, "Товар не найден или цена не указана.")
	case errors.Is(err, app.ErrPurchaseKind):
		fail(w, 400, "Некорректный вид покупки.")
	case errors.Is(err, app.ErrProfileRead):
		fail(w, 503, "Не удалось обновить профиль.")
	case errors.Is(err, purchasestore.ErrInsufficientFunds):
		fail(w, 409, "Недостаточно ресурсов.")
	case errors.Is(err, purchasestore.ErrLevelRequired):
		fail(w, 409, "Недостаточный уровень.")
	case errors.Is(err, purchasestore.ErrLimitReached):
		fail(w, 409, "Достигнут предел товара.")
	case errors.Is(err, purchasestore.ErrAlreadyOwned):
		fail(w, 409, "Персонаж уже принадлежит профилю.")
	case errors.Is(err, purchasestore.ErrNotOwned):
		fail(w, 409, "Персонаж ещё не принадлежит профилю.")
	case errors.Is(err, purchasestore.ErrPriceChanged):
		fail(w, 409, "Цена изменилась, обновите каталог.")
	case errors.Is(err, operation.ErrConflict):
		fail(w, 409, "Идентификатор операции уже использован с другими данными.")
	default:
		fail(w, 503, "Покупка пока недоступна.")
	}
}
func contextID(r *http.Request) string {
	v := r.PathValue("context")
	if v == "" {
		v, _ = r.Context().Value(telemetryContextKey{}).(string)
	}
	if len(v) < 12 || len(v) > 80 {
		return ""
	}
	for _, x := range v {
		if (x < 'a' || x > 'z') && (x < '0' || x > '9') && x != '-' {
			return ""
		}
	}
	return v
}
func cookieNameFor(r *http.Request) string {
	if v := contextID(r); v != "" {
		return cookieName + "_" + v
	}
	return cookieName
}

type catalogItemResponse struct {
	catalog.Item
	UsesPerTier int `json:"uses_per_tier"`
}

type catalogResponse struct {
	ContentVersion string                `json:"content_version"`
	Locations      []catalog.Location    `json:"locations"`
	Characters     []catalog.Character   `json:"characters"`
	Items          []catalogItemResponse `json:"items"`
	Colors         []catalog.Color       `json:"colors"`
	Offers         []catalog.Offer       `json:"offers"`
	Maps           []catalog.Arena       `json:"maps"`
	Levels         []catalog.Level       `json:"levels"`
	Economy        catalog.EconomyRules  `json:"economy"`
	MatchRewards   catalog.MatchRewards  `json:"match_rewards"`
}

func validOperationID(value string) bool {
	if uuid.Validate(value) == nil {
		return true
	}
	if len(value) != 32 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
