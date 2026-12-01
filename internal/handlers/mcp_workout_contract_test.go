package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/danilminakov/nutrigrid-server/internal/dailylog"
	"github.com/google/uuid"
	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPWorkoutContractStaysLegacy(t *testing.T) {
	user := uuid.New()
	data := &fakeMCPData{workouts: []dailylog.Workout{{LocalID: 1, Date: "2026-12-01", Exercises: []dailylog.Exercise{{Name: "Press", MuscleGroup: "Грудь"}}}}}
	verifier := fakeMCPVerifier{"legacy": &mcpauth.TokenInfo{Scopes: []string{"workouts:read"}, Expiration: time.Now().Add(time.Hour), UserID: user.String(), Extra: map[string]any{"nutrigrid_user_id": user.String()}}}
	server := newMCPTestHTTPServer(t, data, verifier)
	defer server.Close()
	session := connectMCPTestClient(t, server.URL+"/mcp", "legacy")
	defer session.Close()
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name != "get_workouts_by_date" {
			continue
		}
		schema, err := json.Marshal(tool.OutputSchema)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"muscle_groups", "muscle_group_id"} {
			if strings.Contains(string(schema), `"`+name+`":`) {
				t.Errorf("REST field %s leaked into existing MCP output schema", name)
			}
		}
	}
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_workouts_by_date", Arguments: map[string]any{"date": "2026-12-01"}})
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), `"muscle_groups":`) || strings.Contains(string(body), `"muscle_group_id":`) {
		t.Errorf("REST fields leaked into existing MCP result: %s", body)
	}
}
