package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/danilminakov/nutrigrid-server/internal/auth"
)

type fakeGoogleVerifier struct {
	subject string
	err     error
}

func (v fakeGoogleVerifier) Verify(_ context.Context, token string) (string, error) {
	if token != "valid-google-id-token" {
		return "", errors.New("invalid token")
	}
	return v.subject, v.err
}

type fakeGoogleIdentityLinker struct {
	byUser map[uuid.UUID]string
	bySub  map[string]uuid.UUID
	calls  int
	userID uuid.UUID
}

func newFakeGoogleIdentityLinker() *fakeGoogleIdentityLinker {
	return &fakeGoogleIdentityLinker{
		byUser: make(map[uuid.UUID]string),
		bySub:  make(map[string]uuid.UUID),
	}
}

func (s *fakeGoogleIdentityLinker) LinkGoogleIdentity(_ context.Context, userID uuid.UUID, googleSub string) error {
	s.calls++
	s.userID = userID
	if owner, ok := s.bySub[googleSub]; ok && owner != userID {
		return auth.ErrGoogleIdentityConflict
	}
	if existingSub, ok := s.byUser[userID]; ok && existingSub != googleSub {
		return auth.ErrGoogleIdentityConflict
	}
	s.byUser[userID] = googleSub
	s.bySub[googleSub] = userID
	return nil
}

func TestLinkGoogleUsesAuthenticatedUser(t *testing.T) {
	userID := uuid.New()
	linker := newFakeGoogleIdentityLinker()
	handler := &AuthHandler{
		GoogleVerifier:       fakeGoogleVerifier{subject: "google-sub-1"},
		GoogleIdentityLinker: linker,
	}

	signingKey := []byte(strings.Repeat("k", 32))
	router := chi.NewRouter()
	router.With(auth.Middleware(signingKey)).Post("/v1/auth/google/link", handler.LinkGoogle)
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/google/link", strings.NewReader(`{"id_token":"valid-google-id-token"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+auth.IssueBearer(userID, signingKey))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	var response map[string]bool
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !response["linked"] {
		t.Fatalf("response = %v, want linked=true", response)
	}
	if linker.userID != userID || linker.byUser[userID] != "google-sub-1" {
		t.Fatalf("linker state = %+v, want Google subject linked to authenticated user %s", linker, userID)
	}
}

func TestLinkGoogleRejectsInvalidIDToken(t *testing.T) {
	linker := newFakeGoogleIdentityLinker()
	handler := &AuthHandler{
		GoogleVerifier:       fakeGoogleVerifier{subject: "google-sub-1"},
		GoogleIdentityLinker: linker,
	}

	recorder := serveGoogleLink(handler, uuid.New(), `{"id_token":"not-a-valid-token"}`)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
	if linker.calls != 0 {
		t.Fatalf("LinkGoogleIdentity called %d times for invalid token, want 0", linker.calls)
	}
}

func TestLinkGoogleIsIdempotentForSameUserAndSubject(t *testing.T) {
	linker := newFakeGoogleIdentityLinker()
	handler := &AuthHandler{
		GoogleVerifier:       fakeGoogleVerifier{subject: "google-sub-1"},
		GoogleIdentityLinker: linker,
	}
	userID := uuid.New()

	for i := 0; i < 2; i++ {
		recorder := serveGoogleLink(handler, userID, `{"id_token":"valid-google-id-token"}`)
		if recorder.Code != http.StatusOK {
			t.Fatalf("attempt %d status = %d, want %d; body=%s", i+1, recorder.Code, http.StatusOK, recorder.Body.String())
		}
	}
	if linker.calls != 2 {
		t.Fatalf("LinkGoogleIdentity called %d times, want 2", linker.calls)
	}
}

func TestLinkGoogleReturnsConflictForExistingLink(t *testing.T) {
	t.Run("Google identity belongs to another user", func(t *testing.T) {
		linker := newFakeGoogleIdentityLinker()
		otherUserID := uuid.New()
		linker.byUser[otherUserID] = "google-sub-1"
		linker.bySub["google-sub-1"] = otherUserID
		handler := &AuthHandler{
			GoogleVerifier:       fakeGoogleVerifier{subject: "google-sub-1"},
			GoogleIdentityLinker: linker,
		}

		recorder := serveGoogleLink(handler, uuid.New(), `{"id_token":"valid-google-id-token"}`)
		if recorder.Code != http.StatusConflict {
			t.Fatalf("status = %d, want %d", recorder.Code, http.StatusConflict)
		}
	})

	t.Run("user already has a different Google identity", func(t *testing.T) {
		linker := newFakeGoogleIdentityLinker()
		userID := uuid.New()
		linker.byUser[userID] = "google-sub-old"
		linker.bySub["google-sub-old"] = userID
		handler := &AuthHandler{
			GoogleVerifier:       fakeGoogleVerifier{subject: "google-sub-new"},
			GoogleIdentityLinker: linker,
		}

		recorder := serveGoogleLink(handler, userID, `{"id_token":"valid-google-id-token"}`)
		if recorder.Code != http.StatusConflict {
			t.Fatalf("status = %d, want %d", recorder.Code, http.StatusConflict)
		}
	})
}

func TestLinkGoogleRejectsUserIDInBody(t *testing.T) {
	linker := newFakeGoogleIdentityLinker()
	handler := &AuthHandler{
		GoogleVerifier:       fakeGoogleVerifier{subject: "google-sub-1"},
		GoogleIdentityLinker: linker,
	}

	recorder := serveGoogleLink(handler, uuid.New(), `{"id_token":"valid-google-id-token","user_id":"another-user"}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
	if linker.calls != 0 {
		t.Fatalf("LinkGoogleIdentity called %d times for body with user_id, want 0", linker.calls)
	}
}

func TestLinkGoogleRequiresAuthenticatedUser(t *testing.T) {
	handler := &AuthHandler{
		GoogleVerifier:       fakeGoogleVerifier{subject: "google-sub-1"},
		GoogleIdentityLinker: newFakeGoogleIdentityLinker(),
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/google/link", strings.NewReader(`{"id_token":"valid-google-id-token"}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()

	handler.LinkGoogle(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

func TestLinkGoogleRequiresJSONContentType(t *testing.T) {
	handler := &AuthHandler{
		GoogleVerifier:       fakeGoogleVerifier{subject: "google-sub-1"},
		GoogleIdentityLinker: newFakeGoogleIdentityLinker(),
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/google/link", strings.NewReader(`{"id_token":"valid-google-id-token"}`))
	request = request.WithContext(auth.WithUser(request.Context(), uuid.New()))
	recorder := httptest.NewRecorder()

	handler.LinkGoogle(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

func serveGoogleLink(handler *AuthHandler, userID uuid.UUID, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/google/link", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request = request.WithContext(auth.WithUser(request.Context(), userID))
	recorder := httptest.NewRecorder()
	handler.LinkGoogle(recorder, request)
	return recorder
}
