package provider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"testing"
)

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "i/o timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

func TestMapError(t *testing.T) {
	dial := &url.Error{Op: "Post", URL: "https://x/chat/completions", Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}}

	tests := []struct {
		name           string
		err            error
		wantStatus     int
		wantType       string
		wantCode       string
		wantRetryAfter string
	}{
		{"400 keeps provider code", &UpstreamError{Provider: "openai", Status: 400, Message: "bad", Code: "invalid_value"}, 400, "invalid_request_error", "invalid_value", ""},
		{"404", &UpstreamError{Provider: "openai", Status: 404, Message: "no model"}, 404, "invalid_request_error", "", ""},
		{"422", &UpstreamError{Provider: "openai", Status: 422, Message: "bad"}, 422, "invalid_request_error", "", ""},
		{"413", &UpstreamError{Provider: "openai", Status: 413, Message: "too big"}, 413, "invalid_request_error", "", ""},
		{"401", &UpstreamError{Provider: "openai", Status: 401, Message: "bad key", Code: "invalid_api_key"}, 502, "api_error", "provider_auth_failed", ""},
		{"403", &UpstreamError{Provider: "openai", Status: 403, Message: "forbidden"}, 502, "api_error", "provider_auth_failed", ""},
		{"429", &UpstreamError{Provider: "openai", Status: 429, Message: "slow down", RetryAfter: "7"}, 429, "rate_limit_error", "rate_limit_exceeded", "7"},
		{"500", &UpstreamError{Provider: "openai", Status: 500, Message: "oops"}, 502, "api_error", "provider_error", ""},
		{"mid-stream", &UpstreamError{Provider: "openai", Status: 0, Message: "overloaded"}, 502, "api_error", "provider_error", ""},
		{"deadline", context.DeadlineExceeded, 504, "api_error", "provider_timeout", ""},
		{"wrapped deadline", fmt.Errorf("openai: %w", context.DeadlineExceeded), 504, "api_error", "provider_timeout", ""},
		{"net timeout", &url.Error{Op: "Post", URL: "https://x", Err: timeoutErr{}}, 504, "api_error", "provider_timeout", ""},
		{"dial", dial, 502, "api_error", "provider_unavailable", ""},
		{"unexpected EOF", io.ErrUnexpectedEOF, 502, "api_error", "provider_unavailable", ""},
		{"unknown", errors.New("something odd"), 502, "api_error", "provider_unavailable", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MapError(tt.err)
			if got == nil {
				t.Fatal("MapError returned nil")
			}
			if got.HTTPStatus != tt.wantStatus || got.Type != tt.wantType || got.Code != tt.wantCode {
				t.Errorf("got %d %s %q, want %d %s %q", got.HTTPStatus, got.Type, got.Code, tt.wantStatus, tt.wantType, tt.wantCode)
			}
			if got.RetryAfter != tt.wantRetryAfter {
				t.Errorf("RetryAfter = %q, want %q", got.RetryAfter, tt.wantRetryAfter)
			}
			if got.Message == "" {
				t.Error("Message must not be empty")
			}
		})
	}
}

func TestMapError_MessageNamesProvider(t *testing.T) {
	got := MapError(&UpstreamError{Provider: "groq", Status: 401, Message: "bad key"})
	if !strings.Contains(got.Message, "groq") || !strings.Contains(got.Message, "bad key") {
		t.Errorf("Message = %q, want provider code and provider message", got.Message)
	}
}

func TestMapError_Nil(t *testing.T) {
	if got := MapError(nil); got != nil {
		t.Errorf("MapError(nil) = %v, want nil", got)
	}
}
