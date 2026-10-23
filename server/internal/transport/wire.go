// Package transport owns untrusted HTTP and WebSocket boundary decoding.
package transport

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
)

const MaxWireCursor = uint64(9_007_199_254_740_991)

type WireInput struct {
	Kind      string
	Direction string
	Item      string
	Pressed   bool
	Cursor    uint64
}

// SupportedWireVersion accepts the legacy omitted version and exactly v=1.
func SupportedWireVersion(query url.Values) bool {
	versions, present := query["v"]
	return !present || len(versions) == 1 && versions[0] == "1"
}

// SameHostOrigin allows legacy requests without Origin and requires exact host
// equality for browser-originated sockets.
func SameHostOrigin(request *http.Request) bool {
	origin := request.Header.Get("Origin")
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") &&
		parsed.Host != "" && parsed.User == nil && parsed.Path == "" &&
		parsed.RawQuery == "" && parsed.Fragment == "" && strings.EqualFold(parsed.Host, request.Host)
}

// DecodeWireInput validates one complete v1 wire command without consulting a
// session, room, world, socket, clock, or storage.
func DecodeWireInput(body []byte) (WireInput, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	var fields map[string]json.RawMessage
	if err := decoder.Decode(&fields); err != nil || fields == nil {
		if err == nil {
			err = errors.New("game message must be an object")
		}
		return WireInput{}, err
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return WireInput{}, errors.New("multiple JSON values")
	}
	kind, err := requiredString(fields, "type")
	if err != nil {
		return WireInput{}, err
	}
	switch kind {
	case "heartbeat":
		if !exactFields(fields, "type") {
			return WireInput{}, errors.New("invalid heartbeat fields")
		}
		return WireInput{Kind: kind}, nil
	case "move":
		if !exactFields(fields, "type", "direction", "pressed", "cursor") {
			return WireInput{}, errors.New("invalid move fields")
		}
		direction, err := requiredString(fields, "direction")
		if err != nil {
			return WireInput{}, err
		}
		pressed, err := requiredBool(fields, "pressed")
		if err != nil {
			return WireInput{}, err
		}
		cursor, err := requiredCursor(fields)
		if err != nil {
			return WireInput{}, err
		}
		if !validDirection(direction) {
			return WireInput{}, errors.New("invalid move direction")
		}
		return WireInput{Kind: kind, Direction: direction, Pressed: pressed, Cursor: cursor}, nil
	case "bomb":
		if !exactFields(fields, "type", "cursor") {
			return WireInput{}, errors.New("invalid bomb fields")
		}
		cursor, err := requiredCursor(fields)
		if err != nil {
			return WireInput{}, err
		}
		return WireInput{Kind: kind, Cursor: cursor}, nil
	case "select_item", "use_item":
		if !exactFields(fields, "type", "item", "cursor") {
			return WireInput{}, errors.New("invalid item action fields")
		}
		item, err := requiredString(fields, "item")
		if err != nil || !ValidWireItemCode(item) {
			return WireInput{}, errors.New("invalid item")
		}
		cursor, err := requiredCursor(fields)
		if err != nil {
			return WireInput{}, err
		}
		return WireInput{Kind: kind, Item: item, Cursor: cursor}, nil
	default:
		return WireInput{}, errors.New("unknown game message")
	}
}

func ValidWireItemCode(value string) bool {
	if len(value) == 0 || len(value) > 64 || value[0] < 'a' || value[0] > 'z' {
		return false
	}
	for _, char := range value[1:] {
		if (char < 'a' || char > 'z') && (char < '0' || char > '9') && char != '-' {
			return false
		}
	}
	return true
}

func exactFields(fields map[string]json.RawMessage, allowed ...string) bool {
	if len(fields) != len(allowed) {
		return false
	}
	for _, name := range allowed {
		if _, ok := fields[name]; !ok {
			return false
		}
	}
	return true
}

func requiredString(fields map[string]json.RawMessage, name string) (string, error) {
	raw, ok := fields[name]
	if !ok || bytes.Equal(raw, []byte("null")) {
		return "", errors.New("string field is required")
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", errors.New("string field is invalid")
	}
	return value, nil
}

func requiredBool(fields map[string]json.RawMessage, name string) (bool, error) {
	raw, ok := fields[name]
	if !ok || bytes.Equal(raw, []byte("null")) {
		return false, errors.New("boolean field is required")
	}
	var value bool
	if err := json.Unmarshal(raw, &value); err != nil {
		return false, errors.New("boolean field is invalid")
	}
	return value, nil
}

func requiredCursor(fields map[string]json.RawMessage) (uint64, error) {
	raw, ok := fields["cursor"]
	if !ok || bytes.Equal(raw, []byte("null")) {
		return 0, errors.New("input cursor is required")
	}
	var number float64
	if err := json.Unmarshal(raw, &number); err != nil || math.IsNaN(number) ||
		math.IsInf(number, 0) || math.Trunc(number) != number || number < 1 ||
		number > float64(MaxWireCursor) {
		return 0, errors.New("input cursor is invalid")
	}
	return uint64(number), nil
}

func validDirection(value string) bool {
	switch value {
	case "up", "down", "left", "right":
		return true
	default:
		return false
	}
}
