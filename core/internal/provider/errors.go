package provider

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
)

// MapError turns an adapter error into the error the gateway returns to the client.
// A provider's 401/403 becomes 502 so clients do not confuse it with a wrong gateway password.
func MapError(err error) *llm.APIError {
	if err == nil {
		return nil
	}

	var up *UpstreamError
	if errors.As(err, &up) {
		return mapUpstream(up)
	}
	var apiErr *llm.APIError // the adapter's own answer, e.g. Unsupported
	if errors.As(err, &apiErr) {
		return apiErr
	}

	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return &llm.APIError{
			HTTPStatus: http.StatusGatewayTimeout,
			Message:    fmt.Sprintf("provider did not respond in time: %v", err),
			Type:       "api_error",
			Code:       "provider_timeout",
		}
	}

	return &llm.APIError{
		HTTPStatus: http.StatusBadGateway,
		Message:    fmt.Sprintf("provider is unavailable: %v", err),
		Type:       "api_error",
		Code:       "provider_unavailable",
	}
}

func mapUpstream(up *UpstreamError) *llm.APIError {
	msg := fmt.Sprintf("%s: %s", up.Provider, up.Message)
	switch {
	case up.Status == http.StatusUnauthorized || up.Status == http.StatusForbidden:
		return &llm.APIError{
			HTTPStatus: http.StatusBadGateway,
			Message:    msg + " (check the provider API key)",
			Type:       "api_error",
			Code:       "provider_auth_failed",
		}
	case up.Status == http.StatusTooManyRequests:
		code := up.Code
		if code == "" {
			code = "rate_limit_exceeded"
		}
		return &llm.APIError{
			HTTPStatus: http.StatusTooManyRequests,
			RetryAfter: up.RetryAfter,
			Message:    msg,
			Type:       "rate_limit_error",
			Code:       code,
		}
	case up.Status >= 400 && up.Status < 500:
		return &llm.APIError{
			HTTPStatus: up.Status,
			Message:    msg,
			Type:       "invalid_request_error",
			Code:       up.Code,
		}
	default: // 5xx, an error inside a stream, or an odd status
		return &llm.APIError{
			HTTPStatus: http.StatusBadGateway,
			Message:    msg,
			Type:       "api_error",
			Code:       "provider_error",
		}
	}
}
