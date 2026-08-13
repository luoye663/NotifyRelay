package auth

import (
	"context"
	"net/http"
	"strings"

	"github.com/luoye663/NotifyRelay/internal/httpapi/response"
)

type apiTokenKey struct{}

func APITokenFromContext(ctx context.Context) (APIToken, bool) {
	item, ok := ctx.Value(apiTokenKey{}).(APIToken)
	return item, ok
}

func (s *Service) RequireAPIToken(requiredScopes ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			scheme, value, ok := strings.Cut(r.Header.Get("Authorization"), " ")
			if !ok || !strings.EqualFold(scheme, "Bearer") {
				response.Error(w, r, http.StatusUnauthorized, "INVALID_TOKEN", "API Token 无效", nil)
				return
			}
			item, err := s.AuthenticateAPIToken(r.Context(), value, requiredScopes...)
			if err != nil {
				status := http.StatusUnauthorized
				if errorsIsScope(err) {
					status = http.StatusForbidden
				}
				code := "INVALID_TOKEN"
				message := "API Token 无效"
				if status == http.StatusForbidden {
					code = "SCOPE_DENIED"
					message = "API Token 权限不足"
				}
				response.Error(w, r, status, code, message, nil)
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), apiTokenKey{}, item)))
		})
	}
}

func errorsIsScope(err error) bool { return err == ErrScope }
