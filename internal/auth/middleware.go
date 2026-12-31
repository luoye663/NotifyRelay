package auth

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"

	appmiddleware "github.com/luoye663/NotifyRelay/internal/httpapi/middleware"
	"github.com/luoye663/NotifyRelay/internal/httpapi/response"
)

type apiTokenKey struct{}

func APITokenFromContext(ctx context.Context) (TokenMetadata, bool) {
	item, ok := ctx.Value(apiTokenKey{}).(TokenMetadata)
	return item, ok
}

func RequestClientIP(r *http.Request) string {
	if ip := appmiddleware.ClientIP(r); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func (s *Service) RequireAPIToken(requiredScopes ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := RequestClientIP(r)
			if limited, retryAfter := s.APITokenAuthRateLimited(ip); limited {
				w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
				response.Error(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "Too many authentication failures. Try again later", nil)
				return
			}
			scheme, value, ok := strings.Cut(r.Header.Get("Authorization"), " ")
			if !ok || !strings.EqualFold(scheme, "Bearer") {
				s.RecordAPITokenAuthFailure(ip)
				response.Error(w, r, http.StatusUnauthorized, "INVALID_TOKEN", "Invalid API token", nil)
				return
			}
			item, err := s.AuthenticateAPIToken(r.Context(), value, requiredScopes...)
			if err != nil {
				status := http.StatusUnauthorized
				if errorsIsScope(err) {
					status = http.StatusForbidden
				}
				code := "INVALID_TOKEN"
				message := "Invalid API token"
				if status == http.StatusForbidden {
					code = "SCOPE_DENIED"
					message = "Insufficient API token permissions"
				} else {
					s.RecordAPITokenAuthFailure(ip)
				}
				response.Error(w, r, status, code, message, nil)
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), apiTokenKey{}, item)))
		})
	}
}

func errorsIsScope(err error) bool { return err == ErrScope }
