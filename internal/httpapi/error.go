package httpapi

import (
	"encoding/json"
	"net/http"
)

// FieldError is a single field validation error.
type FieldError struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

// ErrorBody is the unified error response envelope.
type ErrorBody struct {
	Error struct {
		Code    string       `json:"code"`
		Message string       `json:"message"`
		Fields  []FieldError `json:"fields"`
	} `json:"error"`
}

// Error codes.
const (
	CodeInvalidArgument    = "INVALID_ARGUMENT"
	CodeNotFound           = "NOT_FOUND"
	CodeConflict           = "CONFLICT"
	CodeRuleConflict       = "RULE_CONFLICT"
	CodeInternal           = "INTERNAL"
	CodeChannelUnavailable = "CHANNEL_UNAVAILABLE"
)

// WriteError writes a unified error response.
func WriteError(w http.ResponseWriter, status int, code, message string, fields []FieldError) {
	if fields == nil {
		fields = []FieldError{}
	}
	body := ErrorBody{}
	body.Error.Code = code
	body.Error.Message = message
	body.Error.Fields = fields
	writeJSON(w, status, body)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Ok writes a 200 JSON response.
func Ok(w http.ResponseWriter, v any) {
	writeJSON(w, http.StatusOK, v)
}

// Created writes a 201 JSON response.
func Created(w http.ResponseWriter, v any) {
	writeJSON(w, http.StatusCreated, v)
}
