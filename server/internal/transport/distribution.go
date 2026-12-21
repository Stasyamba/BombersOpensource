package transport

import (
	"errors"
	"net/http"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
)

type distributionHandlers struct{ service *app.DistributionService }

type providerProof struct {
	Provider string `json:"provider"`
	Proof    string `json:"proof"`
}

type paymentOffer struct {
	SKU   string `json:"sku"`
	Label string `json:"label"`
}

func (h distributionHandlers) login(w http.ResponseWriter, r *http.Request) {
	var request providerProof
	if DecodeJSONBody(w, r, 2*app.MaxProviderProofBytes, &request) != nil {
		distributionError(w, app.ErrInvalidProviderProof)
		return
	}
	prior, _ := credential(r)
	result, err := h.service.Login(r.Context(), request.Provider, request.Proof, prior)
	if err != nil {
		distributionError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeLogin(w, r, result)
}

func (h distributionHandlers) offers(w http.ResponseWriter, r *http.Request) {
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	providers := r.URL.Query()["provider"]
	if len(providers) != 1 {
		distributionError(w, app.ErrInvalidProviderProof)
		return
	}
	ref, offers, err := h.service.Offers(r.Context(), token, providers[0])
	if err != nil {
		distributionError(w, err)
		return
	}
	public := make([]paymentOffer, 0, len(offers))
	for _, offer := range offers {
		public = append(public, paymentOffer{SKU: offer.SKU, Label: offer.Label})
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonOut(w, http.StatusOK, struct {
		CustomerRef string         `json:"customer_ref"`
		Offers      []paymentOffer `json:"offers"`
	}{CustomerRef: ref, Offers: public})
}

func (h distributionHandlers) confirm(w http.ResponseWriter, r *http.Request) {
	var request providerProof
	if DecodeJSONBody(w, r, 2*app.MaxProviderProofBytes, &request) != nil {
		distributionError(w, app.ErrInvalidProviderProof)
		return
	}
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	result, err := h.service.Confirm(r.Context(), token, request.Provider, request.Proof)
	if errors.Is(err, app.ErrProviderProofRejected) {
		failCode(w, http.StatusUnprocessableEntity, "Провайдер не подтвердил покупку.", "provider_proof_rejected")
		return
	}
	if err != nil {
		distributionError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonOut(w, http.StatusOK, profileFromSnapshotAt(result.Snapshot, result.Levels, result.At))
}

func distributionError(w http.ResponseWriter, err error) {
	switch {
	case isSessionFailure(err):
		sessionError(w, err)
	case errors.Is(err, app.ErrInvalidProviderProof):
		failCode(w, http.StatusBadRequest, "Некорректный запрос к провайдеру.", "provider_request_invalid")
	case errors.Is(err, app.ErrProviderUnavailable):
		failCode(w, http.StatusNotFound, "Провайдер недоступен.", "provider_unavailable")
	case errors.Is(err, app.ErrProviderProofRejected):
		failCode(w, http.StatusUnauthorized, "Провайдер не подтвердил запрос.", "provider_proof_rejected")
	case errors.Is(err, app.ErrPaymentAccount), errors.Is(err, session.ErrExternalAccount):
		failCode(w, http.StatusForbidden, "Для операции нужен подтверждённый аккаунт.", "provider_account_mismatch")
	case errors.Is(err, session.ErrSessionActive):
		failCode(w, http.StatusConflict, "Дождитесь завершения активной сессии.", "session_active")
	case errors.Is(err, operation.ErrConflict):
		failCode(w, http.StatusConflict, "Операция уже подтверждена с другими данными.", "payment_conflict")
	default:
		failCode(w, http.StatusServiceUnavailable, "Операция провайдера пока недоступна.", "provider_temporarily_unavailable")
	}
}
