package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSupervisor_RecoveringRespondsWithJSON503(t *testing.T) {
	s := &supervisor{}
	recorder := httptest.NewRecorder()
	s.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	if recorder.Code != http.StatusServiceUnavailable || recorder.Header().Get("Content-Type") != "application/json" || recorder.Body.String() == "" {
		t.Fatalf("recovering response=%d %q %q", recorder.Code, recorder.Header().Get("Content-Type"), recorder.Body.String())
	}
}
