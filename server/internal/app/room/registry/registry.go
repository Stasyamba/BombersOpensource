// Package registry owns the in-memory waiting-room registry.
package registry

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"golang.org/x/text/unicode/norm"
)

var (
	ErrRoomNotFound       = errors.New("room not found")
	ErrRoomFull           = errors.New("room is full")
	ErrMatchStarted       = errors.New("match already started")
	ErrWrongPassword      = errors.New("wrong room password")
	ErrLocationLocked     = errors.New("location is locked")
	ErrInsufficientEnergy = errors.New("insufficient available energy")
	ErrSessionActive      = errors.New("profile already occupies a room")
	ErrRoomKind           = errors.New("room is not available on this route")
	ErrInvalidConfig      = errors.New("room registry configuration is invalid")
)

// ValidationError identifies a rejected request field without echoing secrets.
type ValidationError struct{ Field string }

func (err *ValidationError) Error() string { return "invalid " + err.Field }

// SessionResumer intentionally matches session.Manager.Resume. The caller
// extracts its transport cookie; room request/result values carry no token.
type SessionResumer interface {
	Resume(context.Context, []byte) (session.LoginResult, error)
}

// LocationAccess is the narrow F04/profile policy seam.
type LocationAccess interface {
	Available(profile.Snapshot, string) bool
}

// PasswordEngine performs bounded password work outside Registry ownership.
type PasswordEngine interface {
	Hash(context.Context, string) (PasswordDigest, error)
	Verify(context.Context, string, PasswordDigest) (bool, error)
}

// StringSource supplies room IDs and short codes. UUIDSource is the production
// implementation; deterministic sources are useful only in tests.
type StringSource interface{ NewID() (string, error) }

const shortCodeLength = 8

type PasswordDigest struct {
	Version     int
	MemoryKiB   uint32
	Passes      uint32
	Parallelism uint8
	Salt        []byte
	Sum         []byte
}

type Config struct {
	Sessions  SessionResumer
	Locations LocationAccess
	Passwords PasswordEngine
	IDs       StringSource
}

type CreateRequest struct {
	Title        string
	LocationCode string
	Private      bool
	Password     string
	Capacity     int
	Kind         string // empty/friend for manual rooms; quick is game-owned
}

type MemberView struct {
	ProfileID     string `json:"profile_id"`
	Nickname      string `json:"nickname"`
	CharacterCode string `json:"character_code"`
	Level         int16  `json:"level"`
}

// RoomView is the complete public room projection. It intentionally has no
// plaintext password, password digest, salt, session token, or session ID.
type RoomView struct {
	ID           string       `json:"id"`
	ShortCode    string       `json:"short_code"`
	Title        string       `json:"title"`
	LocationCode string       `json:"location_code"`
	Private      bool         `json:"private"`
	Capacity     int          `json:"capacity"`
	Members      []MemberView `json:"members"`
	Revision     uint64       `json:"revision"`
	Started      bool         `json:"started"`
	Kind         string       `json:"kind"`
}

type Registry struct {
	sessions  SessionResumer
	locations LocationAccess
	passwords PasswordEngine
	ids       StringSource

	mu         sync.RWMutex
	rooms      map[string]*roomState
	byProfile  map[string]string
	shortCodes map[string]struct{}
}

type roomState struct {
	id, shortCode, title, locationCode string
	private                            bool
	password                           PasswordDigest
	capacity                           int
	members                            []MemberView
	revision                           uint64
	started                            bool
	kind                               string
}

func New(config Config) (*Registry, error) {
	if config.Sessions == nil || config.Locations == nil || config.Passwords == nil {
		return nil, ErrInvalidConfig
	}
	if config.IDs == nil {
		config.IDs = UUIDSource{}
	}
	return &Registry{
		sessions: config.Sessions, locations: config.Locations, passwords: config.Passwords, ids: config.IDs,
		rooms: make(map[string]*roomState), byProfile: make(map[string]string), shortCodes: make(map[string]struct{}),
	}, nil
}

func (r *Registry) Create(ctx context.Context, token []byte, request CreateRequest) (RoomView, error) {
	login, err := r.sessions.Resume(ctx, token)
	if err != nil {
		return RoomView{}, err
	}
	if login.Profile.IsBot && request.Kind != "quick" {
		return RoomView{}, ErrRoomKind
	}
	if err := validateCreate(request); err != nil {
		return RoomView{}, err
	}
	if !r.locations.Available(login.Profile, request.LocationCode) {
		return RoomView{}, ErrLocationLocked
	}
	if !hasEntryEnergy(login.Profile) {
		return RoomView{}, ErrInsufficientEnergy
	}

	var digest PasswordDigest
	if request.Private {
		digest, err = r.passwords.Hash(ctx, request.Password)
		if err != nil {
			return RoomView{}, fmt.Errorf("hash room password: %w", err)
		}
	}
	// Expensive work may have outlived the authenticated session. Re-read it
	// before changing registry ownership.
	login, err = r.sessions.Resume(ctx, token)
	if err != nil {
		return RoomView{}, err
	}
	if login.Profile.IsBot && request.Kind != "quick" {
		return RoomView{}, ErrRoomKind
	}
	if !r.locations.Available(login.Profile, request.LocationCode) {
		return RoomView{}, ErrLocationLocked
	}
	if !hasEntryEnergy(login.Profile) {
		return RoomView{}, ErrInsufficientEnergy
	}

	for attempts := 0; attempts < 32; attempts++ {
		id, err := r.ids.NewID()
		if err != nil {
			return RoomView{}, fmt.Errorf("new room id: %w", err)
		}
		shortID, err := r.ids.NewID()
		if err != nil {
			return RoomView{}, fmt.Errorf("new room short code: %w", err)
		}
		shortCode := shortCodeFromID(shortID)
		if shortCode == "" {
			return RoomView{}, errors.New("new room short code is empty")
		}
		title := normalizedTitle(request.Title)
		if title == "" {
			title = "Комната " + shortCode
		}

		r.mu.Lock()
		if _, occupied := r.byProfile[login.Profile.ID]; occupied {
			r.mu.Unlock()
			return RoomView{}, ErrSessionActive
		}
		if _, exists := r.rooms[id]; exists {
			r.mu.Unlock()
			continue
		}
		if _, exists := r.shortCodes[shortCode]; exists {
			r.mu.Unlock()
			continue
		}
		kind := request.Kind
		if kind == "" {
			kind = "friend"
		}
		state := &roomState{id: id, shortCode: shortCode, title: title, locationCode: request.LocationCode, kind: kind,
			private: request.Private, password: cloneDigest(digest), capacity: request.Capacity,
			members: []MemberView{{ProfileID: login.Profile.ID, Nickname: login.Profile.Nickname.Display, CharacterCode: login.Profile.SelectedCharacterCode, Level: login.Profile.Level}}, revision: 1}
		r.rooms[id] = state
		r.shortCodes[shortCode] = struct{}{}
		r.byProfile[login.Profile.ID] = id
		view := state.view()
		r.mu.Unlock()
		return view, nil
	}
	return RoomView{}, errors.New("unable to allocate unique room identifiers")
}

func (r *Registry) Join(ctx context.Context, token []byte, roomID, password string) (RoomView, error) {
	return r.join(ctx, token, roomID, password, "friend")
}

// JoinQuick is called only after the coordinator accepts an active quick
// search or validates a bot assignment. It never selects a room itself.
func (r *Registry) JoinQuick(ctx context.Context, token []byte, roomID string) (RoomView, error) {
	return r.join(ctx, token, roomID, "", "quick")
}

func (r *Registry) join(ctx context.Context, token []byte, roomID, password, kind string) (RoomView, error) {
	login, err := r.sessions.Resume(ctx, token)
	if err != nil {
		return RoomView{}, err
	}
	if login.Profile.IsBot && kind != "quick" {
		return RoomView{}, ErrRoomKind
	}

	r.mu.RLock()
	state := r.rooms[roomID]
	if state == nil {
		r.mu.RUnlock()
		return RoomView{}, ErrRoomNotFound
	}
	if state.kind != kind {
		r.mu.RUnlock()
		return RoomView{}, ErrRoomKind
	}
	if memberRoom, occupied := r.byProfile[login.Profile.ID]; occupied {
		if memberRoom == roomID {
			view := state.view()
			r.mu.RUnlock()
			return view, nil
		}
		r.mu.RUnlock()
		return RoomView{}, ErrSessionActive
	}
	if state.started {
		r.mu.RUnlock()
		return RoomView{}, ErrMatchStarted
	}
	if len(state.members) >= state.capacity {
		r.mu.RUnlock()
		return RoomView{}, ErrRoomFull
	}
	private, digest, locationCode := state.private, cloneDigest(state.password), state.locationCode
	r.mu.RUnlock()

	if !r.locations.Available(login.Profile, locationCode) {
		return RoomView{}, ErrLocationLocked
	}
	if !hasEntryEnergy(login.Profile) {
		return RoomView{}, ErrInsufficientEnergy
	}
	if private {
		ok, err := r.passwords.Verify(ctx, password, digest)
		if err != nil {
			return RoomView{}, fmt.Errorf("verify room password: %w", err)
		}
		if !ok {
			return RoomView{}, ErrWrongPassword
		}
	}

	login, err = r.sessions.Resume(ctx, token)
	if err != nil {
		return RoomView{}, err
	}
	if login.Profile.IsBot && kind != "quick" {
		return RoomView{}, ErrRoomKind
	}
	if !r.locations.Available(login.Profile, locationCode) {
		return RoomView{}, ErrLocationLocked
	}
	if !hasEntryEnergy(login.Profile) {
		return RoomView{}, ErrInsufficientEnergy
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state = r.rooms[roomID]
	if state == nil {
		return RoomView{}, ErrRoomNotFound
	}
	if state.kind != kind {
		return RoomView{}, ErrRoomKind
	}
	if memberRoom, occupied := r.byProfile[login.Profile.ID]; occupied {
		if memberRoom == roomID {
			return state.view(), nil
		}
		return RoomView{}, ErrSessionActive
	}
	if state.started {
		return RoomView{}, ErrMatchStarted
	}
	if len(state.members) >= state.capacity {
		return RoomView{}, ErrRoomFull
	}
	state.members = append(state.members, MemberView{ProfileID: login.Profile.ID, Nickname: login.Profile.Nickname.Display, CharacterCode: login.Profile.SelectedCharacterCode, Level: login.Profile.Level})
	state.revision++
	r.byProfile[login.Profile.ID] = roomID
	return state.view(), nil
}

func (r *Registry) Leave(ctx context.Context, token []byte, roomID string) error {
	login, err := r.sessions.Resume(ctx, token)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.rooms[roomID]
	if state == nil {
		return ErrRoomNotFound
	}
	if r.byProfile[login.Profile.ID] != roomID {
		return ErrSessionActive
	}
	for i, member := range state.members {
		if member.ProfileID == login.Profile.ID {
			state.members = append(state.members[:i], state.members[i+1:]...)
			break
		}
	}
	delete(r.byProfile, login.Profile.ID)
	if len(state.members) == 0 {
		delete(r.rooms, roomID)
		delete(r.shortCodes, state.shortCode)
		return nil
	}
	state.revision++
	return nil
}

func (r *Registry) List(ctx context.Context, token []byte) ([]RoomView, error) {
	if _, err := r.sessions.Resume(ctx, token); err != nil {
		return nil, err
	}
	r.mu.RLock()
	rooms := make([]RoomView, 0, len(r.rooms))
	for _, state := range r.rooms {
		if state.kind == "friend" {
			rooms = append(rooms, state.view())
		}
	}
	r.mu.RUnlock()
	sort.Slice(rooms, func(i, j int) bool { return rooms[i].ID < rooms[j].ID })
	return rooms, nil
}

func (r *Registry) Find(ctx context.Context, token []byte, locationCode string) (RoomView, error) {
	login, err := r.sessions.Resume(ctx, token)
	if err != nil {
		return RoomView{}, err
	}
	if !r.locations.Available(login.Profile, locationCode) {
		return RoomView{}, ErrLocationLocked
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var candidates []RoomView
	for _, state := range r.rooms {
		if state.locationCode == locationCode && state.kind == "friend" && !state.private && !state.started && len(state.members) < state.capacity {
			candidates = append(candidates, state.view())
		}
	}
	if len(candidates) == 0 {
		return RoomView{}, ErrRoomNotFound
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].ID < candidates[j].ID })
	return candidates[0], nil
}

// QuickRooms exposes only game-owned quick candidates to the coordinator.
func (r *Registry) QuickRooms(locationCode string) []RoomView {
	r.mu.RLock()
	defer r.mu.RUnlock()
	rooms := make([]RoomView, 0)
	for _, state := range r.rooms {
		if state.kind == "quick" && state.locationCode == locationCode && !state.started && len(state.members) < state.capacity {
			rooms = append(rooms, state.view())
		}
	}
	sort.Slice(rooms, func(i, j int) bool { return rooms[i].ID < rooms[j].ID })
	return rooms
}

// MarkStarted is the small state boundary needed to reject late live joins.
// S04 does not create or run a match game.
func (r *Registry) MarkStarted(roomID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.rooms[roomID]
	if state == nil {
		return ErrRoomNotFound
	}
	if !state.started {
		state.started = true
		state.revision++
	}
	return nil
}

// Current returns the safe owner projection for a profile's occupied room.
// It deliberately does not resume a session: callers that already performed
// authentication (or the expiry owner) must be able to inspect membership
// without turning that read into another activity write.
func (r *Registry) Current(profileID string) (RoomView, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	roomID, ok := r.byProfile[profileID]
	if !ok {
		return RoomView{}, false
	}
	state := r.rooms[roomID]
	if state == nil {
		return RoomView{}, false
	}
	return state.view(), true
}

// Room returns the safe owner projection by ID.
func (r *Registry) Room(roomID string) (RoomView, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	state := r.rooms[roomID]
	if state == nil {
		return RoomView{}, false
	}
	return state.view(), true
}

// MarkWaiting makes a finished/cancelled room eligible for its next attempt.
// Members remain in their slots; only the match gate changes.
func (r *Registry) MarkWaiting(roomID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.rooms[roomID]
	if state == nil {
		return ErrRoomNotFound
	}
	if state.started {
		state.started = false
		state.revision++
	}
	return nil
}

// LeaveProfile is the lifecycle-owner counterpart of Leave. Session expiry
// has already identified the profile and cannot safely call Resume again.
func (r *Registry) LeaveProfile(profileID string) (RoomView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	roomID, occupied := r.byProfile[profileID]
	if !occupied {
		return RoomView{}, false
	}
	state := r.rooms[roomID]
	if state == nil {
		delete(r.byProfile, profileID)
		return RoomView{}, false
	}
	for i, member := range state.members {
		if member.ProfileID == profileID {
			state.members = append(state.members[:i], state.members[i+1:]...)
			break
		}
	}
	delete(r.byProfile, profileID)
	if len(state.members) == 0 {
		delete(r.rooms, roomID)
		delete(r.shortCodes, state.shortCode)
		return RoomView{ID: roomID}, true
	}
	state.revision++
	return state.view(), true
}

func (state *roomState) view() RoomView {
	members := append([]MemberView(nil), state.members...)
	return RoomView{ID: state.id, ShortCode: state.shortCode, Title: state.title, LocationCode: state.locationCode,
		Private: state.private, Capacity: state.capacity, Members: members, Revision: state.revision, Started: state.started, Kind: state.kind}
}

func validateCreate(request CreateRequest) error {
	if request.Kind != "" && request.Kind != "friend" && request.Kind != "quick" {
		return &ValidationError{Field: "kind"}
	}
	if request.Capacity < 2 || request.Capacity > 4 {
		return &ValidationError{Field: "capacity"}
	}
	if request.LocationCode == "" {
		return &ValidationError{Field: "location_code"}
	}
	if _, err := validateTitle(request.Title); err != nil {
		return err
	}
	if request.Private {
		if !validPassword(request.Password) {
			return &ValidationError{Field: "password"}
		}
	} else if request.Password != "" {
		return &ValidationError{Field: "password"}
	}
	return nil
}

func validateTitle(title string) (string, error) {
	if !utf8.ValidString(title) {
		return "", &ValidationError{Field: "title"}
	}
	title = normalizedTitle(title)
	if title == "" {
		return title, nil
	}
	if !validVisibleString(title) || utf8.RuneCountInString(title) > 40 {
		return "", &ValidationError{Field: "title"}
	}
	return title, nil
}

func normalizedTitle(title string) string { return strings.Trim(norm.NFC.String(title), " ") }

// shortCodeFromID preserves deterministic test IDs while compacting the
// production UUID to an eight-character, human-distinguishable room label.
func shortCodeFromID(id string) string {
	code := strings.ReplaceAll(id, "-", "")
	if len(code) > shortCodeLength {
		return code[:shortCodeLength]
	}
	return code
}

func validPassword(password string) bool {
	return utf8.ValidString(password) && utf8.RuneCountInString(password) >= 4 && utf8.RuneCountInString(password) <= 64 && validVisibleString(password)
}

func validVisibleString(value string) bool {
	for _, runeValue := range value {
		if !unicode.IsPrint(runeValue) || unicode.IsControl(runeValue) || unicode.Is(unicode.Cf, runeValue) {
			return false
		}
	}
	return true
}

func hasEntryEnergy(snapshot profile.Snapshot) bool {
	return snapshot.Energy.Units-int64(snapshot.Energy.ReservedUses) >= 3
}

func cloneDigest(digest PasswordDigest) PasswordDigest {
	digest.Salt = append([]byte(nil), digest.Salt...)
	digest.Sum = append([]byte(nil), digest.Sum...)
	return digest
}

// UUIDSource creates RFC 4122 version-4 UUID strings for production room IDs.
type UUIDSource struct{}

func (UUIDSource) NewID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("read room uuid randomness: %w", err)
	}
	raw[6] = raw[6]&0x0f | 0x40
	raw[8] = raw[8]&0x3f | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", raw[0:4], raw[4:6], raw[6:8], raw[8:10], raw[10:16]), nil
}
