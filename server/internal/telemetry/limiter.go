package telemetry

import (
	"sync"
	"time"
)

// Limiter bounds trace admission at both client-run and global scope. It is
// used only by telemetry HTTP; actor and websocket hot paths never call it.
type Limiter struct {
	mu         sync.Mutex
	now        func() time.Time
	clientRate float64
	globalRate float64
	capacity   float64
	maxClients int
	global     bucket
	clients    map[string]bucket
}

type bucket struct {
	tokens float64
	at     time.Time
}

type LimitConfig struct {
	Now               func() time.Time
	ClientBytesSecond float64
	GlobalBytesSecond float64
	BurstBytes        int
	MaxClients        int
}

func NewLimiter(config LimitConfig) *Limiter {
	if config.Now == nil {
		config.Now = time.Now
	}
	return &Limiter{now: config.Now, clientRate: config.ClientBytesSecond, globalRate: config.GlobalBytesSecond, capacity: float64(config.BurstBytes), maxClients: config.MaxClients, clients: map[string]bucket{}}
}

func (l *Limiter) Allow(client string, bytes int) (allowed bool, retryAfter time.Duration) {
	if bytes < 1 || l.capacity <= 0 || l.clientRate <= 0 || l.globalRate <= 0 || l.maxClients < 1 || !validPart(client) {
		return false, 0
	}
	now := l.now()
	cost := float64(bytes)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.expireIdleLocked(now)
	clientBucket, known := l.clients[client]
	if !known && len(l.clients) >= l.maxClients {
		return false, time.Second
	}
	clientBucket = refill(clientBucket, now, l.clientRate, l.capacity)
	l.global = refill(l.global, now, l.globalRate, l.capacity)
	if clientBucket.tokens < cost || l.global.tokens < cost {
		shortage := maxFloat(cost-clientBucket.tokens, cost-l.global.tokens)
		rate := minFloat(l.clientRate, l.globalRate)
		return false, time.Duration(shortage / rate * float64(time.Second)).Round(time.Millisecond)
	}
	clientBucket.tokens -= cost
	l.global.tokens -= cost
	l.clients[client] = clientBucket
	return true, 0
}

// expireIdleLocked removes only buckets that would already be fully refilled.
// A later run receives no more than its ordinary burst, while per-run IDs do
// not consume the bounded map forever.
func (l *Limiter) expireIdleLocked(now time.Time) {
	for client, value := range l.clients {
		if value.at.IsZero() || !now.After(value.at) {
			continue
		}
		if value.tokens+now.Sub(value.at).Seconds()*l.clientRate >= l.capacity {
			delete(l.clients, client)
		}
	}
}

func refill(value bucket, now time.Time, rate, capacity float64) bucket {
	if value.at.IsZero() {
		value.tokens, value.at = capacity, now
		return value
	}
	if now.After(value.at) {
		value.tokens = minFloat(capacity, value.tokens+now.Sub(value.at).Seconds()*rate)
		value.at = now
	}
	return value
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
