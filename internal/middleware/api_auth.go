package middleware

import (
	"context"
	"net/http"
	"strings"

	"github.com/oleoleg/project-manager/internal/services"
)

// RequireAPIToken проверяет заголовок Authorization: Bearer <token>
// и кладёт userID в контекст (под ключом AP IUserIDKey).
func RequireAPIToken(auth *services.APIAuthService) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			header := r.Header.Get("Authorization")
			if !strings.HasPrefix(header, "Bearer ") {
				writeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "missing Bearer token")
				return
			}
			token := strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
			uid, ok := auth.Validate(token)
			if !ok {
				writeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid token")
				return
			}
			ctx := context.WithValue(r.Context(), apiUserIDKey{}, uid)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

type apiUserIDKey struct{}

// APIUserIDFromContext — достаёт userID из контекста (если есть).
func APIUserIDFromContext(ctx context.Context) (int64, bool) {
	uid, ok := ctx.Value(apiUserIDKey{}).(int64)
	return uid, ok
}

func writeAPIError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`{"error":{"code":"` + code + `","message":"` + message + `"}}`))
}
