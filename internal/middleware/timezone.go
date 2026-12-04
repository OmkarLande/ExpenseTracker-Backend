package middleware

import (
	"context"
	"net/http"

	"ExpenseTracker-Backend/internal/types"
	"ExpenseTracker-Backend/internal/utils"
)

// TimezoneMiddleware reads the client's IANA timezone (X-Timezone header, or ?tz=) so "a day" means the user's calendar day.
func TimezoneMiddleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			name := r.Header.Get("X-Timezone")
			if name == "" {
				name = r.URL.Query().Get("tz")
			}
			ctx := context.WithValue(r.Context(), types.LocationContextKey, utils.ParseLocation(name))
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
