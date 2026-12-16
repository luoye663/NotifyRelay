package middleware

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/luoye663/NotifyRelay/internal/ids"
)

func TestRecoverer(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := RequestID(ids.Fixed("req-panic-1"), logger)(Recoverer(logger)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("test panic")
	})))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/panic", nil))
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("recoverer returned invalid error envelope: %v body=%s", err, recorder.Body.String())
	}
	if envelope.Error.Code != "INTERNAL_ERROR" || envelope.Error.Message == "" || envelope.RequestID != "req-panic-1" {
		t.Fatalf("unexpected envelope: %+v", envelope)
	}
}

func TestRequestIDPassthroughAndGeneration(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := RequestID(ids.Fixed("generated-id"), logger)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, RequestIDFromContext(r.Context()))
	}))

	t.Run("passthrough", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.Header.Set(RequestIDHeader, "upstream-id")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Header().Get(RequestIDHeader) != "upstream-id" || recorder.Body.String() != "upstream-id" {
			t.Fatalf("request ID was not passed through: header=%q body=%q", recorder.Header().Get(RequestIDHeader), recorder.Body.String())
		}
	})

	t.Run("generated", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
		if recorder.Header().Get(RequestIDHeader) != "generated-id" || recorder.Body.String() != "generated-id" {
			t.Fatalf("request ID was not generated: header=%q body=%q", recorder.Header().Get(RequestIDHeader), recorder.Body.String())
		}
	})
}

func TestBodyLimit(t *testing.T) {
	handler := BodyLimit(4)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
		}
	}))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString("12345")))
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusRequestEntityTooLarge)
	}
}

func TestResponseWriterPreservesStreamingFlush(t *testing.T) {
	recorder := httptest.NewRecorder()
	wrapped := &responseWriter{ResponseWriter: recorder, status: http.StatusOK}
	flusher, ok := any(wrapped).(http.Flusher)
	if !ok {
		t.Fatal("response wrapper dropped http.Flusher")
	}
	_, _ = io.WriteString(wrapped, "data: ready\n\n")
	flusher.Flush()
	if !recorder.Flushed {
		t.Fatal("flush did not reach underlying writer")
	}
}
