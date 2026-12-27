package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOnlyLocalAddresses(t *testing.T) {
	handler := onlyLocalAddresses(8080, http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {}))
	for host, expectedStatus := range map[string]int{
		"localhost:8080":      http.StatusOK,
		"LOCALHOST:8080":      http.StatusOK,
		"127.0.0.1:8080":      http.StatusOK,
		"evil.example:8080":   http.StatusMisdirectedRequest,
		"localhost:9999":      http.StatusMisdirectedRequest,
		"localhost.evil:8080": http.StatusMisdirectedRequest,
	} {
		request := httptest.NewRequest(http.MethodGet, "/overlay/chat", nil)
		request.Host = host
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != expectedStatus {
			t.Errorf("%s: got status %d, expected %d", host, recorder.Code, expectedStatus)
		}
	}
}
