package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"inovation-pantry/internal/models"
	"inovation-pantry/internal/store"
)

type contextKey string

const UserIDKey contextKey = "userID"

// UserIDFromContext retrieves the authenticated user ID from the request context.
func UserIDFromContext(ctx context.Context) (int, bool) {
	id, ok := ctx.Value(UserIDKey).(int)
	return id, ok && id > 0
}

// AuthMiddleware validates the session cookie and injects userID into context.
func AuthMiddleware(s *store.Store) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cookie, err := r.Cookie("session")
			if err != nil {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
				return
			}
			userID, err := s.GetSessionUser(cookie.Value)
			if err != nil {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid or expired session"})
				return
			}
			ctx := context.WithValue(r.Context(), UserIDKey, userID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// AuthHandler handles login, logout, and current-user endpoints.
type AuthHandler struct {
	Store      *store.Store
	DemoPantry []models.PantryItem
}

func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}

	// Normalize username
	username := strings.ToLower(strings.TrimSpace(req.Username))
	if len(username) == 0 || len(username) > 64 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "username must be 1-64 characters"})
		return
	}
	if len(req.Password) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "password required"})
		return
	}

	ip := r.RemoteAddr
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		ip = strings.SplitN(xff, ",", 2)[0]
	}
	ua := r.Header.Get("User-Agent")

	var userID int
	var eventType string

	existingID, existingHash, err := h.Store.GetUserByUsername(username)
	if err == nil {
		// User exists — verify password
		if bcrypt.CompareHashAndPassword([]byte(existingHash), []byte(req.Password)) != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid password"})
			return
		}
		userID = existingID
		eventType = "login"
	} else {
		// New user — register
		hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "server error"})
			return
		}
		newID, err := h.Store.CreateUser(username, string(hash))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create user"})
			return
		}
		userID = newID
		h.Store.Seed(userID, h.DemoPantry)
		eventType = "register"
	}

	token, err := store.GenerateToken()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "server error"})
		return
	}

	expires := time.Now().Add(30 * 24 * time.Hour)
	if err := h.Store.CreateSession(token, userID, expires); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "server error"})
		return
	}

	h.Store.LogEvent(userID, eventType, fmt.Sprintf(`{"username":%q}`, username), ip, ua)

	http.SetCookie(w, &http.Cookie{
		Name:     "session",
		Value:    token,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   30 * 24 * 60 * 60,
		Path:     "/",
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"user": models.User{ID: userID, Username: username},
	})
}

func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie("session"); err == nil {
		h.Store.DeleteSession(cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "session",
		Value:    "",
		HttpOnly: true,
		MaxAge:   -1,
		Path:     "/",
	})
	w.WriteHeader(http.StatusOK)
}

func (h *AuthHandler) Me(w http.ResponseWriter, r *http.Request) {
	userID, ok := UserIDFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not authenticated"})
		return
	}
	username, err := h.Store.GetUserByID(userID)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "user not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user": models.User{ID: userID, Username: username},
	})
}
