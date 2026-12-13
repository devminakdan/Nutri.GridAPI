package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/danilminakov/nutrigrid-server/internal/dailylog"
)

type fakeMCPVerifier map[string]*mcpauth.TokenInfo

func (v fakeMCPVerifier) verify(_ context.Context, token string, _ *http.Request) (*mcpauth.TokenInfo, error) {
	info, ok := v[token]
	if !ok {
		return nil, mcpauth.ErrInvalidToken
	}
	return info, nil
}

type fakeMCPData struct {
	mu           sync.Mutex
	weights      map[uuid.UUID]dailylog.WeightMeasurement
	workouts     []dailylog.Workout
	meals        []dailylog.Meal
	lastUserID   uuid.UUID
	workoutCalls int
	mealCalls    int
	weightCalls  int
}

func (d *fakeMCPData) GetLatestWeight(_ context.Context, userID uuid.UUID) (dailylog.WeightMeasurement, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastUserID = userID
	d.weightCalls++
	measurement, ok := d.weights[userID]
	if !ok {
		return dailylog.WeightMeasurement{}, errors.New("not found")
	}
	return measurement, nil
}

func (d *fakeMCPData) GetWorkoutsByDate(_ context.Context, userID uuid.UUID, _ string) ([]dailylog.Workout, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastUserID = userID
	d.workoutCalls++
	return d.workouts, nil
}

func (d *fakeMCPData) GetMealsByDate(_ context.Context, userID uuid.UUID, _ string) ([]dailylog.Meal, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastUserID = userID
	d.mealCalls++
	return d.meals, nil
}

func TestMCPStreamableHTTPIsolationAndScopeEnforcement(t *testing.T) {
	userA, userB := uuid.New(), uuid.New()
	data := &fakeMCPData{
		weights: map[uuid.UUID]dailylog.WeightMeasurement{
			userA: {ID: uuid.New(), WeightKG: 61.2, MeasuredAt: time.Date(2025, 1, 2, 7, 0, 0, 0, time.UTC)},
			userB: {ID: uuid.New(), WeightKG: 89.4, MeasuredAt: time.Date(2025, 1, 3, 7, 0, 0, 0, time.UTC)},
		},
		workouts: []dailylog.Workout{{LocalID: 77, Date: "2025-01-02", DurationMin: 45}},
	}
	verifier := fakeMCPVerifier{
		"user-a-weight": {
			Scopes: []string{"weight:read"}, Expiration: time.Now().Add(time.Hour),
			UserID: userA.String() + ":family-a", Extra: map[string]any{"nutrigrid_user_id": userA.String()},
		},
		"user-b-weight": {
			Scopes: []string{"weight:read"}, Expiration: time.Now().Add(time.Hour),
			UserID: userB.String() + ":family-b", Extra: map[string]any{"nutrigrid_user_id": userB.String()},
		},
		"user-a-workouts": {
			Scopes: []string{"workouts:read"}, Expiration: time.Now().Add(time.Hour),
			UserID: userA.String() + ":family-workouts", Extra: map[string]any{"nutrigrid_user_id": userA.String()},
		},
	}

	server := newMCPTestHTTPServer(t, data, verifier)
	defer server.Close()

	weightA := connectMCPTestClient(t, server.URL+"/mcp", "user-a-weight")
	defer weightA.Close()
	resultA, err := weightA.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_latest_weight"})
	if err != nil {
		t.Fatalf("get_latest_weight user A: %v", err)
	}
	bodyA, _ := json.Marshal(resultA.StructuredContent)
	if !strings.Contains(string(bodyA), `61.2`) {
		t.Fatalf("user A result = %s, want 61.2 kg", bodyA)
	}
	if data.lastUserID != userA {
		t.Fatalf("store received user %s, want user A %s", data.lastUserID, userA)
	}

	weightB := connectMCPTestClient(t, server.URL+"/mcp", "user-b-weight")
	defer weightB.Close()
	resultB, err := weightB.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_latest_weight"})
	if err != nil {
		t.Fatalf("get_latest_weight user B: %v", err)
	}
	bodyB, _ := json.Marshal(resultB.StructuredContent)
	if !strings.Contains(string(bodyB), `89.4`) || strings.Contains(string(bodyB), `61.2`) {
		t.Fatalf("user B result = %s, expected only user B data", bodyB)
	}
	if data.lastUserID != userB {
		t.Fatalf("store received user %s, want user B %s", data.lastUserID, userB)
	}

	workouts := connectMCPTestClient(t, server.URL+"/mcp", "user-a-workouts")
	defer workouts.Close()
	result, err := workouts.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "get_workouts_by_date", Arguments: map[string]any{"date": "2025-01-02"},
	})
	if err != nil {
		t.Fatalf("get_workouts_by_date: %v", err)
	}
	workoutJSON, _ := json.Marshal(result.StructuredContent)
	if result.IsError || !strings.Contains(string(workoutJSON), `77`) || data.lastUserID != userA || data.workoutCalls != 1 {
		t.Fatalf("workout result=%s, store user=%s calls=%d", workoutJSON, data.lastUserID, data.workoutCalls)
	}

	invalidDate, err := workouts.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "get_workouts_by_date", Arguments: map[string]any{"date": "not-a-date"},
	})
	if err != nil || !invalidDate.IsError || data.workoutCalls != 1 {
		t.Fatalf("invalid date result=%+v err=%v workout store calls=%d", invalidDate, err, data.workoutCalls)
	}

	denied, err := workouts.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "get_meals_by_date", Arguments: map[string]any{"date": "2025-01-02"},
	})
	if err != nil {
		t.Fatalf("scope-denied call returned protocol error: %v", err)
	}
	if !denied.IsError || data.mealCalls != 0 {
		t.Fatalf("scope-denied result=%+v, meal store calls=%d; want tool error and no data access", denied, data.mealCalls)
	}
}

func TestMCPStreamableHTTPReturnsEmptyListsAndMissingWeight(t *testing.T) {
	userID := uuid.New()
	data := &fakeMCPData{weights: map[uuid.UUID]dailylog.WeightMeasurement{}}
	verifier := fakeMCPVerifier{
		"nutrition": {
			Scopes: []string{"nutrition:read"}, Expiration: time.Now().Add(time.Hour),
			UserID: userID.String() + ":family", Extra: map[string]any{"nutrigrid_user_id": userID.String()},
		},
		"weight": {
			Scopes: []string{"weight:read"}, Expiration: time.Now().Add(time.Hour),
			UserID: userID.String() + ":family-weight", Extra: map[string]any{"nutrigrid_user_id": userID.String()},
		},
	}
	server := newMCPTestHTTPServer(t, data, verifier)
	defer server.Close()

	nutrition := connectMCPTestClient(t, server.URL+"/mcp", "nutrition")
	defer nutrition.Close()
	result, err := nutrition.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "get_meals_by_date", Arguments: map[string]any{"date": "2025-01-02"},
	})
	if err != nil {
		t.Fatalf("get_meals_by_date: %v", err)
	}
	if result.IsError {
		t.Fatalf("empty meals returned tool error: %+v", result)
	}
	encoded, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	if !strings.Contains(string(encoded), `[]`) || data.mealCalls != 1 {
		t.Fatalf("empty result=%s, calls=%d; want empty array and one store call", encoded, data.mealCalls)
	}

	weight := connectMCPTestClient(t, server.URL+"/mcp", "weight")
	defer weight.Close()
	missing, err := weight.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_latest_weight"})
	if err != nil || !missing.IsError {
		t.Fatalf("missing weight result=%+v err=%v, want tool-level not-found error", missing, err)
	}
}

func TestMCPStreamableHTTPRejectsMissingAndInvalidTokens(t *testing.T) {
	data := &fakeMCPData{weights: map[uuid.UUID]dailylog.WeightMeasurement{}}
	server := newMCPTestHTTPServer(t, data, fakeMCPVerifier{})
	defer server.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil)
	transport := &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp"}
	if _, err := client.Connect(context.Background(), transport, nil); err == nil {
		t.Fatal("Connect without bearer token succeeded, want authorization failure")
	}

	invalidClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil)
	invalidTransport := &mcp.StreamableClientTransport{
		Endpoint:   server.URL + "/mcp",
		HTTPClient: bearerHTTPClient("not-valid"),
	}
	if _, err := invalidClient.Connect(context.Background(), invalidTransport, nil); err == nil {
		t.Fatal("Connect with invalid bearer token succeeded, want authorization failure")
	}
}

func TestMCPOriginAndHostProtection(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	handler := mcpOriginHostProtection("http://api.example.test", []string{"https://trusted.example.test"}, next)

	for _, test := range []struct {
		name   string
		host   string
		origin string
		method string
		status int
	}{
		{name: "allowed trusted origin", host: "api.example.test", origin: "https://trusted.example.test", method: http.MethodPost, status: http.StatusOK},
		{name: "trusted CORS preflight", host: "api.example.test", origin: "https://trusted.example.test", method: http.MethodOptions, status: http.StatusNoContent},
		{name: "untrusted origin", host: "api.example.test", origin: "https://attacker.example", method: http.MethodPost, status: http.StatusForbidden},
		{name: "invalid host", host: "attacker.example", method: http.MethodPost, status: http.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, "http://api.example.test/mcp", strings.NewReader(`{}`))
			request.Host = test.host
			if test.origin != "" {
				request.Header.Set("Origin", test.origin)
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != test.status {
				t.Fatalf("status = %d, want %d", recorder.Code, test.status)
			}
		})
	}
}

func TestMCPHostProtectionRequiresPublicHTTPS(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	handler := mcpHostProtection("https://api.example.test", next)

	request := httptest.NewRequest(http.MethodPost, "http://api.example.test/mcp", strings.NewReader(`{}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUpgradeRequired {
		t.Fatalf("without forwarded TLS, status = %d, want %d", recorder.Code, http.StatusUpgradeRequired)
	}

	request = httptest.NewRequest(http.MethodPost, "http://api.example.test/mcp", strings.NewReader(`{}`))
	request.Header.Set("X-Forwarded-Proto", "https")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("with trusted HTTPS proxy header, status = %d, want %d", recorder.Code, http.StatusOK)
	}
}

func newMCPTestHTTPServer(t *testing.T, data MCPDataReader, verifier fakeMCPVerifier) *httptest.Server {
	t.Helper()
	var once sync.Once
	var handler http.Handler
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() {
			metadataURL := server.URL + "/.well-known/oauth-protected-resource/mcp"
			handler = NewMCPHTTPHandler(data, verifier.verify, server.URL, metadataURL, nil)
		})
		handler.ServeHTTP(w, r)
	}))
	return server
}

func connectMCPTestClient(t *testing.T, endpoint, token string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   endpoint,
		HTTPClient: bearerHTTPClient(token),
	}, nil)
	if err != nil {
		t.Fatalf("connect MCP client: %v", err)
	}
	return session
}

type bearerRoundTripper struct {
	token string
	next  http.RoundTripper
}

func (t bearerRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	clone := request.Clone(request.Context())
	clone.Header.Set("Authorization", "Bearer "+t.token)
	return t.next.RoundTrip(clone)
}

func bearerHTTPClient(token string) *http.Client {
	return &http.Client{Transport: bearerRoundTripper{token: token, next: http.DefaultTransport}}
}

func (d *fakeMCPData) VisitWorkouts(_ context.Context, userID uuid.UUID, q dailylog.HistoryQuery, visit func(dailylog.Workout)) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastUserID = userID
	d.workoutCalls++
	for _, w := range d.workouts {
		visit(w)
	}
	return nil
}
