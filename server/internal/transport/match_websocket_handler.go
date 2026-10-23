package transport

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/coder/websocket"
)

const (
	maxMatchWSMessageBytes = 4 << 10
	maxMatchInputsSecond   = 60
	matchInputBurst        = 30
)

type MatchWebSocketHandler struct {
	gateway app.MatchGateway
	sockets *SocketRegistry
}

func NewMatchWebSocketHandler(gateway app.MatchGateway, sockets *SocketRegistry) http.HandlerFunc {
	handler := MatchWebSocketHandler{gateway: gateway, sockets: sockets}
	return handler.ServeHTTP
}

func (h MatchWebSocketHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !SupportedWireVersion(r.URL.Query()) {
		fail(w, http.StatusBadRequest, "Неподдерживаемая версия игрового соединения.")
		return
	}
	if !SameHostOrigin(r) {
		fail(w, http.StatusForbidden, "Источник игрового соединения не разрешён.")
		return
	}
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	admission, err := h.gateway.AuthorizeMatch(r.Context(), token)
	if err != nil {
		h.admissionError(w, err)
		return
	}
	socket, err := AcceptWebSocket(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	if h.sockets == nil {
		socket.AbortAndJoin()
		return
	}
	lease, err := h.sockets.Register(socket)
	if err != nil {
		socket.AbortAndJoin()
		return
	}
	defer lease.Done()
	socket.SetReadLimit(maxMatchWSMessageBytes)
	connection, err := admission.ConnectMatch(r.Context())
	if err != nil {
		closeMatchSocket(socket, err)
		return
	}
	defer connection.Close()

	closerDone := make(chan struct{})
	writerDone := make(chan struct{})
	handlerDone := make(chan struct{})
	connection.BindTransportLifecycle(handlerDone, writerDone, closerDone)
	defer close(handlerDone)
	go func() {
		defer close(closerDone)
		select {
		case terminal := <-connection.Terminals():
			closeMatchTerminalCause(socket, terminal.Cause)
			return
		default:
		}
		select {
		case terminal := <-connection.Terminals():
			closeMatchTerminalCause(socket, terminal.Cause)
		case <-connection.Done():
			if terminal, requested := connection.TerminalRequest(); requested {
				closeMatchTerminalCause(socket, terminal.Cause)
				return
			}
			socket.AbortAndJoin()
		}
	}()
	go func() {
		defer close(writerDone)
		for {
			select {
			case <-connection.Done():
				return
			case snapshot := <-connection.Snapshots():
				writeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
				started := time.Now()
				encoded, encodeErr := EncodeMatchView(snapshot)
				if encodeErr != nil {
					cancel()
					connection.Stop()
					return
				}
				err := socket.Write(writeCtx, websocket.MessageText, encoded)
				cancel()
				connection.ObserveWriter(time.Since(started), err != nil)
				if err != nil {
					connection.Stop()
					return
				}
			}
		}
	}()
	defer func() {
		connection.Close()
		<-writerDone
		<-closerDone
	}()

	limiter := newMatchInputLimiter(time.Now())
	for {
		kind, body, err := socket.Read(r.Context())
		if err != nil {
			return
		}
		if kind != websocket.MessageText {
			closeMatchTerminal(connection, app.MatchTerminalTextUnsupported)
			return
		}
		value, err := DecodeWireInput(body)
		if err != nil {
			closeMatchTerminal(connection, app.MatchTerminalInvalidMessage)
			return
		}
		if !limiter.allow(time.Now()) {
			closeMatchTerminal(connection, app.MatchTerminalInputRateExceeded)
			return
		}
		if err := connection.Submit(r.Context(), app.MatchInput{Kind: value.Kind, Direction: value.Direction, Item: value.Item, Pressed: value.Pressed, Cursor: value.Cursor}); err != nil {
			closeMatchSocket(socket, err)
			return
		}
	}
}

func (h MatchWebSocketHandler) admissionError(w http.ResponseWriter, err error) {
	switch {
	case isSessionFailure(err):
		sessionError(w, err)
	case errors.Is(err, app.ErrMatchNotParticipant):
		fail(w, http.StatusForbidden, "Вы не участник текущего матча.")
	default:
		fail(w, http.StatusServiceUnavailable, "Сервер восстанавливает соединение с игрой.")
	}
}

func closeMatchTerminal(connection app.MatchConnection, cause app.MatchTerminalCause) {
	connection.RequestTerminal(app.MatchTerminal{Cause: cause})
}

func closeMatchTerminalCause(socket *Socket, cause app.MatchTerminalCause) {
	switch cause {
	case app.MatchTerminalGenerationStopped:
		socket.CloseGracefully(websocket.StatusGoingAway, "generation stopped")
	case app.MatchTerminalOwnershipLost:
		socket.CloseGracefully(websocket.StatusPolicyViolation, "ownership lost")
	case app.MatchTerminalRoundComplete:
		socket.CloseGracefully(websocket.StatusNormalClosure, "round complete")
	case app.MatchTerminalTextUnsupported:
		socket.CloseGracefully(websocket.StatusUnsupportedData, "text messages required")
	case app.MatchTerminalInvalidMessage:
		socket.CloseGracefully(websocket.StatusUnsupportedData, "invalid game message")
	case app.MatchTerminalInputRateExceeded:
		socket.CloseGracefully(websocket.StatusPolicyViolation, "input rate exceeded")
	default:
		socket.CloseGracefully(websocket.StatusTryAgainLater, "session unavailable")
	}
}

func closeMatchSocket(socket *Socket, err error) {
	switch {
	case errors.Is(err, app.ErrMatchBusy):
		socket.CloseGracefully(websocket.StatusTryAgainLater, "match input busy")
	case errors.Is(err, app.ErrMatchConnectBusy):
		socket.CloseGracefully(websocket.StatusTryAgainLater, "match busy")
	case errors.Is(err, app.ErrMatchUnavailable):
		socket.CloseGracefully(websocket.StatusPolicyViolation, "ownership lost")
	case errors.Is(err, session.ErrConnectionActive):
		socket.CloseGracefully(websocket.StatusCode(4409), "control already attached")
	case errors.Is(err, session.ErrExpired), errors.Is(err, session.ErrOldEpoch):
		socket.CloseGracefully(websocket.StatusCode(4401), "session ended")
	default:
		socket.CloseGracefully(websocket.StatusTryAgainLater, "session unavailable")
	}
}

type matchInputLimiter struct {
	tokens float64
	last   time.Time
}

func newMatchInputLimiter(now time.Time) matchInputLimiter {
	return matchInputLimiter{tokens: matchInputBurst, last: now}
}
func (l *matchInputLimiter) allow(now time.Time) bool {
	if now.After(l.last) {
		l.tokens = min(float64(matchInputBurst), l.tokens+now.Sub(l.last).Seconds()*maxMatchInputsSecond)
		l.last = now
	}
	if l.tokens < 1 {
		return false
	}
	l.tokens--
	return true
}
