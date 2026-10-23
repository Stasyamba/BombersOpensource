//go:build integration

package f01_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestIntegrationBombersHealthzAndSIGTERM(t *testing.T) {
	listenAddr := unusedLoopbackAddress(t)
	command := exec.Command(binaryPath)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	command.Env = commandEnvironment(map[string]string{
		listenAddrEnv:      listenAddr,
		shutdownTimeoutEnv: "1s",
	})
	if err := command.Start(); err != nil {
		t.Fatalf("start bombers: %v", err)
	}

	shutdown := func() {
		if command.ProcessState == nil {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	}
	t.Cleanup(shutdown)

	response := waitForHealthz(t, "http://"+listenAddr+"/healthz")
	defer func(close func() error) { _ = close() }(response.Body.Close)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET /healthz status = %d, want %d", response.StatusCode, http.StatusOK)
	}
	if got, want := response.Header.Get("Content-Type"), "application/json"; got != want {
		t.Errorf("GET /healthz Content-Type = %q, want %q", got, want)
	}
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read GET /healthz response: %v", err)
	}
	var health map[string]string
	if err := json.Unmarshal(body, &health); err != nil {
		t.Fatalf("decode GET /healthz body %q: %v", body, err)
	}
	if got, want := health["status"], "ok"; got != want {
		t.Errorf("GET /healthz status body = %q, want %q", got, want)
	}

	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("send SIGTERM: %v", err)
	}
	if err := waitForExit(command, 5*time.Second); err != nil {
		t.Fatalf("bombers did not stop cleanly after SIGTERM: %v\n%s", err, stderr.String())
	}
}

func unusedLoopbackAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("allocate loopback port: %v", err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("release loopback port: %v", err)
	}
	return address
}

func waitForHealthz(t *testing.T, url string) *http.Response {
	t.Helper()
	client := &http.Client{Timeout: 200 * time.Millisecond}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		response, err := client.Get(url)
		if err == nil {
			return response
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("GET %s did not become available within 5s", url)
	return nil
}

func waitForExit(command *exec.Cmd, timeout time.Duration) error {
	result := make(chan error, 1)
	go func() {
		result <- command.Wait()
	}()

	select {
	case err := <-result:
		return err
	case <-time.After(timeout):
		return fmt.Errorf("timeout after %s", timeout)
	}
}
