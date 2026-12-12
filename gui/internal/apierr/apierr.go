// Package apierr writes errors of the GUI's own Go side in the core's format (api.md, section 1),
// so the frontend parses them with the same code as the core's errors.
package apierr

import (
	"encoding/json"
	"net/http"
)

type body struct {
	Error detail `json:"error"`
}

type detail struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    string `json:"code"`
}

// Write sends {"error":{message,type,code}}; type follows the status the way the core does it.
func Write(w http.ResponseWriter, status int, code, message string) {
	typ := "invalid_request_error"
	if status >= 500 {
		typ = "api_error"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body{detail{Message: message, Type: typ, Code: code}})
}
