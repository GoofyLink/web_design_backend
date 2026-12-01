package middleware

import (
	"net/http"

	"github.com/zeromicro/go-zero/rest/handler"
)

// CommonJwtAuthMiddleware validates JWT when an Authorization header is present
// and passes requests through directly otherwise.
type CommonJwtAuthMiddleware struct {
	secret string
}

// NewCommonJwtAuthMiddleware creates a CommonJwtAuthMiddleware using secret.
func NewCommonJwtAuthMiddleware(secret string) *CommonJwtAuthMiddleware {
	return &CommonJwtAuthMiddleware{
		secret: secret,
	}
}

// Handle enforces JWT authorization only when the request carries an Authorization header.
func (m *CommonJwtAuthMiddleware) Handle(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if len(r.Header.Get("Authorization")) > 0 {
			authHandler := handler.Authorize(m.secret)
			authHandler(next).ServeHTTP(w, r)
			return
		}
		next(w, r)
	}
}
