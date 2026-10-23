// Package config loads and validates process configuration.
package config

import (
	"fmt"
	"net"
	"strconv"
	"time"
)

const (
	listenAddrEnv      = "BOMBERS_LISTEN_ADDR"
	shutdownTimeoutEnv = "BOMBERS_SHUTDOWN_TIMEOUT"
)

// Config is the validated configuration required to start the bootstrap server.
type Config struct {
	ListenAddr      string
	ShutdownTimeout time.Duration
}

// Load reads the bootstrap configuration through getenv and validates every value.
// The returned errors name configuration keys but never include their values.
func Load(getenv func(string) string) (Config, error) {
	listenAddr, err := listenAddress(getenv(listenAddrEnv))
	if err != nil {
		return Config{}, err
	}

	shutdownTimeout, err := duration(getenv(shutdownTimeoutEnv))
	if err != nil {
		return Config{}, err
	}

	return Config{
		ListenAddr:      listenAddr,
		ShutdownTimeout: shutdownTimeout,
	}, nil
}

func listenAddress(value string) (string, error) {
	if value == "" {
		return "", fmt.Errorf("%s must be set", listenAddrEnv)
	}

	_, port, err := net.SplitHostPort(value)
	if err != nil {
		return "", fmt.Errorf("%s must be a host:port address", listenAddrEnv)
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return "", fmt.Errorf("%s must contain a port from 1 through 65535", listenAddrEnv)
	}

	return value, nil
}

func duration(value string) (time.Duration, error) {
	if value == "" {
		return 0, fmt.Errorf("%s must be set", shutdownTimeoutEnv)
	}

	parsed, err := time.ParseDuration(value)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("%s must be a positive Go duration", shutdownTimeoutEnv)
	}

	return parsed, nil
}
