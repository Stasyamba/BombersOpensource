package app

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/identity"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
)

var (
	ErrProviderUnavailable   = errors.New("distribution provider is unavailable")
	ErrInvalidProviderProof  = errors.New("invalid provider proof request")
	ErrProviderProofRejected = errors.New("provider did not confirm the proof")
	ErrPaymentAccount        = errors.New("payment requires the verified recipient's session")
)

const MaxProviderProofBytes = 16_384
const maxPaymentBalance = 1<<53 - 1 // The playable profile uses a JSON number for crystals.

type VerifiedIdentity struct {
	Subject     string
	DisplayName string
}

// Each registered key denotes one authority, app and environment. The verifier
// is responsible for issuer, audience, freshness and replay checks required by
// its protocol. The game never interprets opaque browser proof itself.
type LoginVerifier interface {
	VerifyLogin(context.Context, string) (VerifiedIdentity, error)
}

type VerifiedPayment struct {
	Merchant      string // stable namespace for the verified merchant, app and environment
	TransactionID string // canonical, stable ID within Merchant
	SKU           string // canonical game SKU bound to the exact product sold
	CustomerRef   string
}

// A verifier returns only a settled purchase of one crystal pack. It verifies
// the merchant, app, environment, exact product, price and customer reference
// using trusted purchase data. Mapping the provider product to the game SKU
// must use the historical binding of the product that was sold.
type PaymentVerifier interface {
	VerifyPayment(context.Context, string) (VerifiedPayment, error)
}

type PaymentOffer struct {
	SKU   string
	Label string
}

type PaymentProvider struct {
	Merchant    string
	Verifier    PaymentVerifier
	Offers      []PaymentOffer
	RetiredSKUs []string
}

type DistributionProviders struct {
	Logins   map[string]LoginVerifier
	Payments map[string]PaymentProvider
}

// ValidateLogins checks the registry both at service construction and during
// the offline login policy check.
func (p DistributionProviders) ValidateLogins() error {
	for name, adapter := range p.Logins {
		if !identity.ValidProvider(name) || adapter == nil {
			return errors.New("invalid login provider configuration")
		}
	}
	return nil
}

type registeredPaymentProvider struct {
	merchant   string
	verifier   PaymentVerifier
	offers     []PaymentOffer
	redeemable map[string]bool
}

type paymentWallet interface {
	Execute(context.Context, operation.Request) (operation.Result, error)
}

type DistributionService struct {
	profiles   *ProfileService
	wallet     paymentWallet
	generation Generation
	logins     map[string]LoginVerifier
	payments   map[string]registeredPaymentProvider
}

func NewDistribution(profiles *ProfileService, wallet paymentWallet, generation Generation, config DistributionProviders) (*DistributionService, error) {
	if profiles == nil || profiles.sessions == nil || (len(config.Payments) != 0 && (wallet == nil || generation == nil)) {
		return nil, errors.New("distribution requires the profile and payment owners")
	}
	if err := config.ValidateLogins(); err != nil {
		return nil, err
	}
	if len(config.Payments) > 0 && len(config.Logins) == 0 {
		return nil, errors.New("payment providers require at least one login provider")
	}
	service := &DistributionService{profiles: profiles, wallet: wallet, generation: generation,
		logins: make(map[string]LoginVerifier, len(config.Logins)), payments: make(map[string]registeredPaymentProvider, len(config.Payments))}
	for name, adapter := range config.Logins {
		service.logins[name] = adapter
	}
	merchants := make(map[string]bool, len(config.Payments))
	for name, provider := range config.Payments {
		if !identity.ValidProvider(name) || !identity.ValidProvider(provider.Merchant) ||
			provider.Verifier == nil || merchants[provider.Merchant] {
			return nil, errors.New("invalid or duplicated payment merchant")
		}
		merchants[provider.Merchant] = true
		skus := make(map[string]bool, len(provider.Offers)+len(provider.RetiredSKUs))
		for _, offer := range provider.Offers {
			if paymentCrystals(offer.SKU) == 0 || !identity.ValidOpaque(offer.Label, 128) || skus[offer.SKU] {
				return nil, errors.New("invalid or duplicated payment offer")
			}
			skus[offer.SKU] = true
		}
		for _, sku := range provider.RetiredSKUs {
			if paymentCrystals(sku) == 0 || skus[sku] {
				return nil, errors.New("invalid or duplicated retired payment SKU")
			}
			skus[sku] = true
		}
		service.payments[name] = registeredPaymentProvider{merchant: provider.Merchant, verifier: provider.Verifier,
			offers: append([]PaymentOffer(nil), provider.Offers...), redeemable: skus}
	}
	return service, nil
}

func (o *DistributionService) Login(ctx context.Context, provider, proof string, priorToken []byte) (LoginResult, error) {
	if !identity.ValidProvider(provider) || !identity.ValidOpaque(proof, MaxProviderProofBytes) {
		return LoginResult{}, ErrInvalidProviderProof
	}
	adapter := o.logins[provider]
	if adapter == nil {
		return LoginResult{}, ErrProviderUnavailable
	}
	verified, err := adapter.VerifyLogin(ctx, proof)
	if err != nil {
		return LoginResult{}, err
	}
	key := identity.External{Provider: provider, Subject: verified.Subject}
	if !key.Valid() {
		return LoginResult{}, ErrProviderProofRejected
	}
	result, err := o.profiles.sessions.LoginExternal(ctx, key, verified.DisplayName, priorToken)
	if err != nil {
		return LoginResult{}, err
	}
	return LoginResult{Token: result.Token, Profile: o.profiles.profileResult(result.Profile)}, nil
}

func (o *DistributionService) Offers(ctx context.Context, token []byte, provider string) (string, []PaymentOffer, error) {
	if !identity.ValidProvider(provider) {
		return "", nil, ErrInvalidProviderProof
	}
	registered, ok := o.payments[provider]
	if !ok {
		return "", nil, ErrProviderUnavailable
	}
	player, err := o.paymentPlayer(ctx, token)
	if err != nil {
		return "", nil, err
	}
	return paymentCustomerRef(registered.merchant, player.ProfileID), append([]PaymentOffer(nil), registered.offers...), nil
}

func (o *DistributionService) Confirm(ctx context.Context, token []byte, provider, proof string) (ProfileResult, error) {
	if !identity.ValidProvider(provider) || !identity.ValidOpaque(proof, MaxProviderProofBytes) {
		return ProfileResult{}, ErrInvalidProviderProof
	}
	registered, ok := o.payments[provider]
	if !ok {
		return ProfileResult{}, ErrProviderUnavailable
	}
	player, err := o.paymentPlayer(ctx, token)
	if err != nil {
		return ProfileResult{}, err
	}
	payment, err := registered.verifier.VerifyPayment(ctx, proof)
	if err != nil {
		return ProfileResult{}, err
	}
	crystals := paymentCrystals(payment.SKU)
	if payment.Merchant != registered.merchant || !identity.ValidOpaque(payment.TransactionID, 512) || crystals == 0 {
		return ProfileResult{}, ErrProviderProofRejected
	}
	if payment.CustomerRef != paymentCustomerRef(registered.merchant, player.ProfileID) {
		return ProfileResult{}, ErrPaymentAccount
	}

	current, err := o.profiles.sessions.ResumeIdentity(ctx, token)
	if err != nil {
		return ProfileResult{}, SessionFailure(err)
	}
	if current != player {
		return ProfileResult{}, ErrPaymentAccount
	}
	if err := ctx.Err(); err != nil {
		return ProfileResult{}, err
	}
	request := paymentCredit(payment, player.ProfileID, crystals, o.generation())
	request.ReplayOnly = !registered.redeemable[payment.SKU]
	_, err = o.wallet.Execute(ctx, request)
	if errors.Is(err, operation.ErrOutcomeUnknown) && ctx.Err() == nil {
		_, err = o.wallet.Execute(ctx, request)
	}
	if errors.Is(err, operation.ErrReplayNotFound) {
		return ProfileResult{}, ErrProviderProofRejected
	}
	if err != nil {
		return ProfileResult{}, err
	}
	login, err := o.profiles.sessions.ResumeActivity(ctx, token)
	if err != nil {
		return ProfileResult{}, SessionFailure(err)
	}
	return o.profiles.profileResult(login.Profile), nil
}

func (o *DistributionService) paymentPlayer(ctx context.Context, token []byte) (session.SessionIdentity, error) {
	player, err := o.profiles.sessions.ResumeActivityIdentity(ctx, token)
	if err != nil {
		return session.SessionIdentity{}, SessionFailure(err)
	}
	if !player.ExternalAuthenticated {
		return session.SessionIdentity{}, ErrPaymentAccount
	}
	return player, nil
}

// The canonical game SKU encodes the immutable grant. The optional version
// identifies different products of the same size without an editable amount.
func paymentCrystals(sku string) int64 {
	pack, ok := strings.CutPrefix(sku, "crystals.")
	if !ok {
		return 0
	}
	amount, version, versioned := strings.Cut(pack, ".")
	if versioned && !identity.ValidProvider(version) {
		return 0
	}
	crystals, err := strconv.ParseInt(amount, 10, 64)
	if err != nil || crystals <= 0 || crystals > maxPaymentBalance || strconv.FormatInt(crystals, 10) != amount {
		return 0
	}
	return crystals
}

func paymentCustomerRef(merchant, profileID string) string {
	ref := sha256.Sum256([]byte("payment-customer:v1\x00" + merchant + "\x00" + profileID))
	return base64.RawURLEncoding.EncodeToString(ref[:])
}

func paymentCredit(payment VerifiedPayment, profileID string, crystals, generation int64) operation.Request {
	// Deduplicate the transaction across profiles, even if a verifier supplies
	// inconsistent account or product facts on a subsequent confirmation.
	transaction := sha256.Sum256([]byte(payment.Merchant + "\x00" + payment.TransactionID))
	key := "external-payment:v1:" + hex.EncodeToString(transaction[:])
	hash := sha256.Sum256([]byte(key + "\x00" + profileID + "\x00" + payment.SKU + "\x00" + strconv.FormatInt(crystals, 10)))
	payload, _ := json.Marshal(struct {
		SKU      string `json:"sku"`
		Crystals string `json:"crystals"`
	}{SKU: payment.SKU, Crystals: strconv.FormatInt(crystals, 10)})
	return operation.Request{OperationKey: key, RequestHash: hash[:], ExpectedGeneration: generation,
		ProfileID: profileID, Kind: "payment.confirmed", Currency: "crystal", Delta: crystals, MaxBalance: maxPaymentBalance,
		Reason: "external_payment_confirmed", Outcome: payload, OutboxType: "profile.payment.confirmed", OutboxPayload: payload}
}
