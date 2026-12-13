package handlers

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/time/rate"

	"github.com/danilminakov/nutrigrid-server/internal/dailylog"
)

type MCPDataReader interface {
	workoutHistoryReader
	GetLatestWeight(ctx context.Context, userID uuid.UUID) (dailylog.WeightMeasurement, error)
	GetWorkoutsByDate(ctx context.Context, userID uuid.UUID, date string) ([]dailylog.Workout, error)
	GetMealsByDate(ctx context.Context, userID uuid.UUID, date string) ([]dailylog.Meal, error)
}

type mcpDateInput struct {
	Date string `json:"date"`
}

func NewMCPHTTPHandler(data MCPDataReader, verifier mcpauth.TokenVerifier, issuer, resourceMetadataURL string, allowedOrigins []string) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "nutrigrid", Version: "1.1.0"}, &mcp.ServerOptions{
		Capabilities:              &mcp.ServerCapabilities{},
		SupportedProtocolVersions: []string{"2025-11-25"},
	})
	mcp.AddTool(server, readTool("get_latest_weight", "Return the authenticated user's latest recorded body-weight measurement in kilograms.", "weight:read"), func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		userID, err := mcpPrincipal(ctx, "weight:read")
		if err != nil {
			return nil, nil, err
		}
		measurement, err := data.GetLatestWeight(ctx, userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, errors.New("no weight measurements")
		}
		if err != nil {
			return nil, nil, errors.New("could not read weight measurement")
		}
		return nil, measurement, nil
	})
	mcp.AddTool(server, readTool("get_workouts_by_date", "Return the authenticated user's non-deleted workout logs for a calendar date in YYYY-MM-DD format.", "workouts:read"), func(ctx context.Context, _ *mcp.CallToolRequest, input mcpDateInput) (*mcp.CallToolResult, any, error) {
		userID, err := mcpPrincipal(ctx, "workouts:read")
		if err != nil {
			return nil, nil, err
		}
		if _, err := time.Parse("2006-01-02", input.Date); err != nil {
			return nil, nil, errors.New("date must use YYYY-MM-DD format")
		}
		workouts, err := data.GetWorkoutsByDate(ctx, userID, input.Date)
		if err != nil {
			return nil, nil, errors.New("could not read workouts")
		}
		return nil, legacyMCPWorkouts(workouts), nil
	})
	mcp.AddTool(server, readTool("get_meals_by_date", "Return the authenticated user's non-deleted meal logs for a calendar date in YYYY-MM-DD format.", "nutrition:read"), func(ctx context.Context, _ *mcp.CallToolRequest, input mcpDateInput) (*mcp.CallToolResult, any, error) {
		userID, err := mcpPrincipal(ctx, "nutrition:read")
		if err != nil {
			return nil, nil, err
		}
		if _, err := time.Parse("2006-01-02", input.Date); err != nil {
			return nil, nil, errors.New("date must use YYYY-MM-DD format")
		}
		meals, err := data.GetMealsByDate(ctx, userID, input.Date)
		if err != nil {
			return nil, nil, errors.New("could not read meals")
		}
		if meals == nil {
			meals = []dailylog.Meal{}
		}
		return nil, meals, nil
	})

	registerWorkoutTools(server, data)

	transport := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		// A TLS proxy may forward a public Host over loopback. For configured
		// HTTPS issuers the outer mcpOriginHostProtection already pins Host
		// to the issuer (including port), enforces HTTPS and checks Origin.
		// Retain the SDK's additional localhost check for local HTTP servers.
		DisableLocalhostProtection: strings.HasPrefix(issuer, "https://"),
		SessionTimeout:             30 * time.Minute,
		MaxRequestBodyBytes:        1 << 20,
	})
	authenticated := mcpauth.RequireBearerToken(verifier, &mcpauth.RequireBearerTokenOptions{
		ResourceMetadataURL: resourceMetadataURL,
	})
	return newMCPRequestLimiter(30, 60).middleware(mcpOriginHostProtection(issuer, allowedOrigins, authenticated(transport)))
}

func mcpPrincipal(ctx context.Context, requiredScope string) (uuid.UUID, error) {
	info := mcpauth.TokenInfoFromContext(ctx)
	if info == nil || !slices.Contains(info.Scopes, requiredScope) {
		return uuid.Nil, fmt.Errorf("missing required scope %s", requiredScope)
	}
	userIDValue, ok := info.Extra["nutrigrid_user_id"].(string)
	if !ok {
		return uuid.Nil, errors.New("invalid authenticated user")
	}
	userID, err := uuid.Parse(userIDValue)
	if err != nil {
		return uuid.Nil, errors.New("invalid authenticated user")
	}
	return userID, nil
}

type rateLimitEntry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

type requestRateLimiter struct {
	mu      sync.Mutex
	clients map[string]*rateLimitEntry
	rate    rate.Limit
	burst   int
	lastGC  time.Time
}

func newMCPRequestLimiter(requestsPerSecond rate.Limit, burst int) *requestRateLimiter {
	return &requestRateLimiter{clients: make(map[string]*rateLimitEntry), rate: requestsPerSecond, burst: burst, lastGC: time.Now()}
}

func (l *requestRateLimiter) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := clientIP(r.RemoteAddr)
		l.mu.Lock()
		entry := l.clients[key]
		if entry == nil {
			entry = &rateLimitEntry{limiter: rate.NewLimiter(l.rate, l.burst)}
			l.clients[key] = entry
		}
		entry.lastSeen = time.Now()
		if time.Since(l.lastGC) > time.Minute {
			for ip, candidate := range l.clients {
				if time.Since(candidate.lastSeen) > 10*time.Minute {
					delete(l.clients, ip)
				}
			}
			l.lastGC = time.Now()
		}
		allowed := entry.limiter.Allow()
		l.mu.Unlock()
		if !allowed {
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func clientIP(remoteAddr string) string {
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		return host
	}
	return remoteAddr
}

func mcpHostProtection(issuer string, next http.Handler) http.Handler {
	publicURL, _ := url.Parse(issuer)
	publicHost := strings.ToLower(publicURL.Host)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if publicURL.Scheme == "https" && r.TLS == nil && !strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			http.Error(w, "HTTPS is required", http.StatusUpgradeRequired)
			return
		}
		if !sameHTTPHost(r.Host, publicHost, publicURL.Scheme) {
			http.Error(w, "invalid Host header", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func mcpOriginHostProtection(issuer string, allowedOrigins []string, next http.Handler) http.Handler {
	allowed := append([]string(nil), allowedOrigins...)
	if publicOrigin, err := normalizeOrigin(issuer); err == nil {
		allowed = append(allowed, publicOrigin)
	}
	originCheck := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originHeaders := r.Header.Values("Origin")
		if len(originHeaders) > 1 {
			http.Error(w, "invalid Origin header", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			normalized, err := normalizeOrigin(origin)
			if err != nil || !slices.Contains(allowed, normalized) {
				http.Error(w, "Origin not allowed", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", normalized)
			w.Header().Add("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Mcp-Session-Id, Mcp-Protocol-Version, Last-Event-ID")
			w.Header().Set("Access-Control-Expose-Headers", "Mcp-Session-Id, Mcp-Protocol-Version, WWW-Authenticate, Last-Event-ID")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
	return mcpHostProtection(issuer, originCheck)
}

func sameHTTPHost(requestHost, expectedHost, scheme string) bool {
	requestHost = strings.ToLower(requestHost)
	expectedHost = strings.ToLower(expectedHost)
	if requestHost == expectedHost {
		return true
	}
	if strings.HasSuffix(expectedHost, ":443") && requestHost == strings.TrimSuffix(expectedHost, ":443") {
		return true
	}
	if strings.HasSuffix(expectedHost, ":80") && requestHost == strings.TrimSuffix(expectedHost, ":80") {
		return true
	}
	host, port, err := net.SplitHostPort(requestHost)
	if err != nil {
		return false
	}
	host = strings.Trim(host, "[]")
	expected := strings.Trim(expectedHost, "[]")
	return host == expected && (scheme == "https" && port == "443" || scheme == "http" && port == "80")
}

func normalizeOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", errors.New("invalid origin")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("invalid origin scheme")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host = net.JoinHostPort(strings.Trim(host, "[]"), port)
	}
	return scheme + "://" + host, nil
}
