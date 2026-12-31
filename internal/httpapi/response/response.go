// Package response writes the common API response envelope.
package response

import (
	"encoding/json"
	"net/http"

	appmiddleware "github.com/luoye663/NotifyRelay/internal/httpapi/middleware"
	"github.com/luoye663/NotifyRelay/internal/providers"
)

type ErrorBody struct {
	Reason      string                     `json:"reason,omitempty"`
	Params      map[string]string          `json:"params,omitempty"`
	FieldErrors providers.ValidationErrors `json:"field_errors,omitempty"`
	Code        string                     `json:"code"`
	Message     string                     `json:"message"`
	Details     map[string]string          `json:"details,omitempty"`
}

func JSON(w http.ResponseWriter, r *http.Request, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data, "request_id": appmiddleware.RequestIDFromContext(r.Context())})
}
func Error(w http.ResponseWriter, r *http.Request, status int, code, message string, details map[string]string) {
	WriteError(w, r, status, ErrorBody{Code: code, Message: message, Details: details})
}

func WriteError(w http.ResponseWriter, r *http.Request, status int, body ErrorBody) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": body, "request_id": appmiddleware.RequestIDFromContext(r.Context())})
}
