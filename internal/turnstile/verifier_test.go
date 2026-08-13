package turnstile

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func TestVerifierBindsActionHostnameAndRequestFields(t *testing.T) {
	var body string
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		data, _ := io.ReadAll(request.Body)
		body = string(data)
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"success":true,"hostname":"notifyrelay.test","action":"login"}`))}, nil
	})}
	valid, err := (&Verifier{Endpoint: siteverifyURL, Client: client}).Verify(context.Background(), "token", "secret", "192.0.2.1", "notifyrelay.test", "")
	if err != nil || !valid {
		t.Fatalf("Verify() = %v, %v", valid, err)
	}
	for _, field := range []string{"response=token", "secret=secret", "remoteip=192.0.2.1"} {
		if !strings.Contains(body, field) {
			t.Fatalf("request body %q omitted %q", body, field)
		}
	}
}

func TestVerifierRejectsWrongContextAndUnavailableResponses(t *testing.T) {
	for _, response := range []string{
		`{"success":false,"hostname":"notifyrelay.test","action":"login"}`,
		`{"success":true,"hostname":"other.test","action":"login"}`,
		`{"success":true,"hostname":"notifyrelay.test","action":"other"}`,
	} {
		client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(response))}, nil
		})}
		valid, err := (&Verifier{Endpoint: siteverifyURL, Client: client}).Verify(context.Background(), "token", "secret", "", "notifyrelay.test", "")
		if err != nil || valid {
			t.Fatalf("response %s = %v, %v", response, valid, err)
		}
	}
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusBadGateway, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("bad gateway"))}, nil
	})}
	if _, err := (&Verifier{Endpoint: siteverifyURL, Client: client}).Verify(context.Background(), "token", "secret", "", "notifyrelay.test", ""); err == nil {
		t.Fatal("non-200 response did not fail closed")
	}
}
