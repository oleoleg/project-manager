package services

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"

	"github.com/oleoleg/project-manager/internal/db"
	"github.com/oleoleg/project-manager/internal/models"
	"golang.org/x/crypto/bcrypt"
)

var (
	ErrAPIInvalidCredentials = errors.New("invalid api credentials")
	ErrUserNotAPI            = errors.New("user is not allowed to use API")
)

// APIAuthService — in-memory хранилище токенов сервисных пользователей.
// Токены живут до перезапуска приложения.
type APIAuthService struct {
	mu       sync.RWMutex
	tokens   map[string]int64 // token -> userID
	userRepo *db.UserRepo
}

func NewAPIAuthService(userRepo *db.UserRepo) *APIAuthService {
	return &APIAuthService{
		tokens:   make(map[string]int64),
		userRepo: userRepo,
	}
}

// Login проверяет учётные данные и возвращает токен.
// Разрешён только пользователям с ролью api (и активным).
func (s *APIAuthService) Login(ctx context.Context, username, password string) (string, error) {
	u, err := s.userRepo.GetByUsername(ctx, username)
	if err != nil {
		return "", ErrInvalidCredentials
	}
	if !u.IsActive {
		return "", ErrUserNotAPI
	}
	if u.RoleCode != models.RoleAPI {
		return "", ErrUserNotAPI
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)); err != nil {
		return "", ErrInvalidCredentials
	}

	token, err := generateToken()
	if err != nil {
		return "", err
	}

	s.mu.Lock()
	s.tokens[token] = u.ID
	s.mu.Unlock()

	return token, nil
}

// Validate проверяет токен и возвращает userID.
func (s *APIAuthService) Validate(token string) (int64, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	uid, ok := s.tokens[token]
	return uid, ok
}

func generateToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
