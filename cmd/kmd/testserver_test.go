package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func newLocalServer(t *testing.T, payload []byte) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write(payload)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/song"
}
