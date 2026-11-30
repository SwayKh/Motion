package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/SwayKh/Motion/internal/auth"
	"github.com/SwayKh/Motion/internal/config"
	"github.com/SwayKh/Motion/internal/db"
	"github.com/SwayKh/Motion/internal/email"
	"github.com/SwayKh/Motion/internal/logger"
	"github.com/SwayKh/Motion/internal/models"
	"github.com/SwayKh/Motion/internal/rate"

	"github.com/google/uuid"
)

func setSessionCookie(w http.ResponseWriter, token string, secure bool, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		MaxAge:   maxAge,
	})
}

func clearSessionCookie(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		MaxAge:   -1,
	})
}

func RegisterHandler(database *sql.DB, cfg *config.Config, regLimiter *rate.Limiter, sender email.Sender) http.HandlerFunc {
	userStore := db.NewUserStore(database)
	sessionStore := db.NewSessionStoreWithConfig(database, cfg.SessionIdleTTL, cfg.SessionTTL)

	return func(w http.ResponseWriter, r *http.Request) {
		if regLimiter != nil {
			if !regLimiter.Allow(rate.ClientIP(r, cfg.TrustedProxies)) {
				writeError(w, http.StatusTooManyRequests, "too many requests")
				return
			}
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxProcessBodySize)
		var req struct {
			Email           string `json:"email"`
			Password        string `json:"password"`
			PasswordConfirm string `json:"passwordConfirm"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		req.Email = strings.TrimSpace(req.Email)
		if req.Password != req.PasswordConfirm {
			writeError(w, http.StatusBadRequest, "passwords do not match")
			return
		}
		if !auth.ValidateEmail(req.Email) {
			writeError(w, http.StatusBadRequest, "invalid email address")
			return
		}
		norm := auth.NormalizeEmail(req.Email)
		if _, err := userStore.GetByNormalizedEmail(norm); err == nil {
			writeError(w, http.StatusConflict, "an account with this email already exists")
			return
		} else if err != db.ErrUserNotFound {
			writeError(w, http.StatusInternalServerError, "failed to create account")
			return
		}

		hash, err := auth.HashPassword(req.Password)
		if err != nil {
			writeError(w, http.StatusBadRequest, "password does not meet policy requirements (minimum 8 characters, at least one letter and one digit)")
			return
		}

		now := time.Now()
		user := &models.User{
			ID:              uuid.NewString(),
			Email:           req.Email,
			NormalizedEmail: norm,
			PasswordHash:    hash,
			Role:            models.UserRoleUser,
			Status:          models.UserStatusActive,
			EmailVerified:   false,
			CreatedAt:       now,
			UpdatedAt:       now,
		}
		if err := userStore.Create(user); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				writeError(w, http.StatusConflict, "an account with this email already exists")
				return
			}
			writeError(w, http.StatusInternalServerError, "failed to create account")
			return
		}

		// Create session
		token, err := auth.GenerateToken()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to create session")
			return
		}
		sess := &models.Session{
			ID:        uuid.NewString(),
			TokenHash: auth.HashToken(token),
			UserID:    user.ID,
			ExpiresAt: time.Now().Add(cfg.SessionTTL),
			CreatedAt: time.Now(),
		}
		if err := sessionStore.Create(sess); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to create session")
			return
		}
		setSessionCookie(w, token, cfg.SecureCookies, int(cfg.SessionTTL.Seconds()))

		// When verification is required, send the confirmation link. Failures
		// must not block account creation; the user can request a new link.
		if cfg.RequireEmailVerification {
			if err := issueVerificationEmail(database, cfg, sender, user); err != nil {
				logger.Error.Printf("sending verification email for user=%s: %v", user.ID, err)
			}
		}

		writeJSON(w, http.StatusCreated, map[string]any{
			"user": map[string]any{
				"id":            user.ID,
				"email":         user.Email,
				"emailVerified": user.EmailVerified,
			},
		})
	}
}

func LoginHandler(database *sql.DB, cfg *config.Config, loginLimiter *rate.Limiter) http.HandlerFunc {
	userStore := db.NewUserStore(database)
	sessionStore := db.NewSessionStoreWithConfig(database, cfg.SessionIdleTTL, cfg.SessionTTL)
	// A real bcrypt hash used to equalise timing when the account does not
	// exist, so login cannot be used to enumerate email addresses.
	dummyHash, _ := auth.HashPassword("motion-dummy-password-1")

	return func(w http.ResponseWriter, r *http.Request) {
		if loginLimiter != nil {
			if !loginLimiter.Allow(rate.ClientIP(r, cfg.TrustedProxies)) {
				writeError(w, http.StatusTooManyRequests, "too many requests")
				return
			}
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxProcessBodySize)
		var req struct {
			Email    string `json:"email"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		norm := auth.NormalizeEmail(req.Email)
		user, err := userStore.GetByNormalizedEmail(norm)
		if err != nil {
			_ = auth.CheckPassword(req.Password, dummyHash)
			if !errors.Is(err, db.ErrUserNotFound) {
				logger.Error.Printf("loading account for login: %v", err)
				writeError(w, http.StatusInternalServerError, "failed to sign in")
				return
			}
			writeError(w, http.StatusUnauthorized, "invalid email or password")
			return
		}
		if err := auth.CheckPassword(req.Password, user.PasswordHash); err != nil {
			writeError(w, http.StatusUnauthorized, "invalid email or password")
			return
		}
		if user.Status != models.UserStatusActive {
			writeError(w, http.StatusUnauthorized, "invalid email or password")
			return
		}

		// Rotate sessions. If existing sessions cannot be revoked, do not
		// create a second valid session on top of them.
		if err := sessionStore.RevokeAllForUser(user.ID); err != nil {
			logger.Error.Printf("revoking sessions for user=%s: %v", user.ID, err)
			writeError(w, http.StatusInternalServerError, "failed to start session")
			return
		}

		token, err := auth.GenerateToken()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to create session")
			return
		}
		sess := &models.Session{
			ID:        uuid.NewString(),
			TokenHash: auth.HashToken(token),
			UserID:    user.ID,
			ExpiresAt: time.Now().Add(cfg.SessionTTL),
			CreatedAt: time.Now(),
		}
		if err := sessionStore.Create(sess); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to create session")
			return
		}
		setSessionCookie(w, token, cfg.SecureCookies, int(cfg.SessionTTL.Seconds()))

		writeJSON(w, http.StatusOK, map[string]any{
			"user": map[string]any{
				"id":    user.ID,
				"email": user.Email,
			},
		})
	}
}

func LogoutHandler(database *sql.DB, cfg *config.Config) http.HandlerFunc {
	sessionStore := db.NewSessionStoreWithConfig(database, cfg.SessionIdleTTL, cfg.SessionTTL)

	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookieName)
		if err == nil && cookie.Value != "" {
			tokenHash := auth.HashToken(cookie.Value)
			// Try to find session by hash
			if sess, err := sessionStore.GetValidByTokenHash(tokenHash); err == nil {
				if err := sessionStore.Revoke(sess.ID); err != nil {
					logger.Error.Printf("revoking session for user=%s: %v", sess.UserID, err)
				}
			}
		}
		clearSessionCookie(w, cfg.SecureCookies)
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func MeHandler(database *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := getUser(r)
		if user == nil {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"user": map[string]any{
				"id":            user.ID,
				"email":         user.Email,
				"role":          user.Role,
				"emailVerified": user.EmailVerified,
			},
		})
	}
}

func ChangePasswordHandler(database *sql.DB, cfg *config.Config) http.HandlerFunc {
	userStore := db.NewUserStore(database)

	return func(w http.ResponseWriter, r *http.Request) {
		user := getUser(r)
		if user == nil {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxProcessBodySize)
		var req struct {
			CurrentPassword    string `json:"currentPassword"`
			NewPassword        string `json:"newPassword"`
			NewPasswordConfirm string `json:"newPasswordConfirm"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if req.NewPassword != req.NewPasswordConfirm {
			writeError(w, http.StatusBadRequest, "passwords do not match")
			return
		}
		if err := auth.CheckPassword(req.CurrentPassword, user.PasswordHash); err != nil {
			writeError(w, http.StatusUnauthorized, "invalid current password")
			return
		}
		hash, err := auth.HashPassword(req.NewPassword)
		if err != nil {
			writeError(w, http.StatusBadRequest, "password does not meet policy requirements (minimum 8 characters, at least one letter and one digit)")
			return
		}
		exceptSessionID := ""
		if sess := getSession(r); sess != nil {
			exceptSessionID = sess.ID
		}
		if err := userStore.UpdatePasswordAndInvalidate(user.ID, hash, exceptSessionID); err != nil {
			logger.Error.Printf("updating password for user=%s: %v", user.ID, err)
			writeError(w, http.StatusInternalServerError, "failed to update password")
			return
		}

		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func RequestPasswordResetHandler(database *sql.DB, cfg *config.Config, resetLimiter *rate.Limiter, sender email.Sender) http.HandlerFunc {
	userStore := db.NewUserStore(database)
	resetStore := db.NewResetTokenStore(database)

	return func(w http.ResponseWriter, r *http.Request) {
		if resetLimiter != nil {
			if !resetLimiter.Allow(rate.ClientIP(r, cfg.TrustedProxies)) {
				writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
				return
			}
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxProcessBodySize)
		var req struct {
			Email string `json:"email"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		norm := auth.NormalizeEmail(req.Email)
		user, err := userStore.GetByNormalizedEmail(norm)
		if err != nil && !errors.Is(err, db.ErrUserNotFound) {
			logger.Error.Printf("loading account for password reset: %v", err)
		}
		if err == nil {
			token, err := auth.GenerateToken()
			if err == nil {
				reset := &models.PasswordResetToken{
					ID:        uuid.NewString(),
					TokenHash: auth.HashToken(token),
					UserID:    user.ID,
					ExpiresAt: time.Now().Add(15 * time.Minute),
					CreatedAt: time.Now(),
				}
				if err := resetStore.ReplaceForUser(reset); err != nil {
					logger.Error.Printf("storing password reset token for user=%s: %v", user.ID, err)
				} else if sender != nil {
					// Deliver out of band. A synchronous SMTP call would make an
					// existing account take noticeably longer than an unknown
					// one, defeating the generic response as an enumeration
					// defence.
					emailAddress := user.Email
					resetToken := token
					go func() {
						defer func() {
							if recovered := recover(); recovered != nil {
								logger.Error.Printf("password reset email worker panicked for user=%s: %v", user.ID, recovered)
							}
						}()
						if err := sender.Send(emailAddress, "Password reset", "Use this token to reset your password: "+resetToken+"\nOr visit: "+cfg.BaseURL+"/reset.html#token="+resetToken); err != nil {
							logger.Error.Printf("sending password reset email for user=%s: %v", user.ID, err)
						}
					}()
				}
				// In dev/test without email, do NOT expose token in API response
			}
		}
		// Always return generic response
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func ResetPasswordHandler(database *sql.DB, cfg *config.Config) http.HandlerFunc {
	resetStore := db.NewResetTokenStore(database)

	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxProcessBodySize)
		var req struct {
			Token              string `json:"token"`
			NewPassword        string `json:"newPassword"`
			NewPasswordConfirm string `json:"newPasswordConfirm"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if req.NewPassword != req.NewPasswordConfirm {
			writeError(w, http.StatusBadRequest, "passwords do not match")
			return
		}
		if req.Token == "" {
			writeError(w, http.StatusBadRequest, "invalid token")
			return
		}
		tokenHash := auth.HashToken(req.Token)
		// Find token to get userID
		reset, err := resetStore.GetValidByTokenHash(tokenHash)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid or expired token")
			return
		}
		hash, err := auth.HashPassword(req.NewPassword)
		if err != nil {
			writeError(w, http.StatusBadRequest, "password does not meet policy requirements (minimum 8 characters, at least one letter and one digit)")
			return
		}
		if err := resetStore.ConsumeTokenAndResetPassword(reset.UserID, tokenHash, hash); err != nil {
			writeError(w, http.StatusBadRequest, "invalid or expired token")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}
