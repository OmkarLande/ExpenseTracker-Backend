package domain_auth

import (
	"net/http"
	"time"

	"ExpenseTracker-Backend/internal/middleware"

	"github.com/go-chi/chi/v5"
	"golang.org/x/time/rate"
)

func RegisterRoutes(r chi.Router, handler *Handler, authMiddleware func(http.Handler) http.Handler) {
	r.Post("/auth/refresh", handler.RefreshToken)
	r.Post("/auth/verify-email", handler.VerifyEmail)

	// Each of these hashes a password or sends an email: 10 at once per IP, then one every 3 seconds.
	r.Group(func(r chi.Router) {
		r.Use(middleware.RateLimitMiddleware(rate.Every(3*time.Second), 10))
		r.Post("/auth/register", handler.Register)
		r.Post("/auth/login", handler.Login)
		r.Post("/auth/forgot-password", handler.ForgotPassword)
		r.Post("/auth/reset-password", handler.ResetPassword)
	})

	// Protected routes
	r.Group(func(r chi.Router) {
		r.Use(authMiddleware)
		r.Post("/auth/logout", handler.Logout)
	})
}
