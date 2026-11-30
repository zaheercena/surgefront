// Package httpx writes the JSON responses used by the HTTP API.
package httpx

import (
	"encoding/json"
	"net/http"
)

// ErrorBody is the error document returned for rejected requests.
type ErrorBody struct {
	Error ErrorDetail `json:"error"`
}

// ErrorDetail identifies a client-visible failure without internal details.
type ErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// WriteJSON writes a JSON document and a trailing newline.
func WriteJSON(w http.ResponseWriter, status int, body any) {
	payload, err := json.Marshal(body)
	if err != nil {
		status = http.StatusInternalServerError
		payload = []byte(`{"error":{"code":"internal_error","message":"internal server error"}}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(payload)
	_, _ = w.Write([]byte("\n"))
}

// WriteError writes the standard error document.
func WriteError(w http.ResponseWriter, status int, code, message string) {
	WriteJSON(w, status, ErrorBody{Error: ErrorDetail{Code: code, Message: message}})
}
