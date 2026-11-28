package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

type handlerTransport struct{ handler http.Handler }

func (t handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	t.handler.ServeHTTP(recorder, r)
	if r.Body != nil {
		_ = r.Body.Close()
	}
	return recorder.Result(), nil
}

type testHTTPServer struct {
	URL    string
	client *http.Client
}

func (s testHTTPServer) Client() *http.Client { return s.client }

func startHTTPTest(tb testing.TB, h http.Handler) testHTTPServer {
	tb.Helper()
	if os.Getenv("ATLAS_TEST_NETWORK") == "1" {
		s := httptest.NewServer(h)
		tb.Cleanup(s.Close)
		return testHTTPServer{URL: s.URL, client: s.Client()}
	}
	return testHTTPServer{URL: "http://atlas.test", client: &http.Client{Transport: handlerTransport{h}}}
}
