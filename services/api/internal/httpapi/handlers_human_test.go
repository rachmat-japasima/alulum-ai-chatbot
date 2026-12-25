package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	conversationapp "github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/conversations"
)

func TestHumanSubmissionStreamContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	conversationID, messageID := uuid.New(), uuid.New()
	for _, replay := range []bool{false, true} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest("POST", "/api/v1/conversations/"+conversationID.String()+"/messages", nil)
		h := handlers{}
		h.streamHumanSubmission(c, &conversationapp.HumanSubmission{
			ConversationID: conversationID, MessageID: messageID, Existing: replay,
		})

		if recorder.Code != 200 {
			t.Fatalf("status = %d", recorder.Code)
		}
		if got := recorder.Header().Get("Content-Type"); got != "text/event-stream" {
			t.Fatalf("content-type = %q", got)
		}
		if got := recorder.Header().Get("X-Vercel-AI-UI-Message-Stream"); got != "v1" {
			t.Fatalf("stream version header = %q", got)
		}
		if got := recorder.Header().Get("X-Conversation-ID"); got != conversationID.String() {
			t.Fatalf("conversation header = %q", got)
		}
		if got := recorder.Header().Get("X-Idempotency-Replay"); (got == "true") != replay {
			t.Fatalf("replay header = %q, replay=%v", got, replay)
		}

		frames := strings.Split(strings.TrimSuffix(recorder.Body.String(), "\n\n"), "\n\n")
		if len(frames) != 3 {
			t.Fatalf("frames = %d, body=%q", len(frames), recorder.Body.String())
		}
		wantTypes := []string{"start", "data-handling", "finish"}
		events := make([]map[string]any, len(frames))
		for i, frame := range frames {
			if !strings.HasPrefix(frame, "data: ") {
				t.Fatalf("frame %d missing data prefix: %q", i, frame)
			}
			if err := json.Unmarshal([]byte(strings.TrimPrefix(frame, "data: ")), &events[i]); err != nil {
				t.Fatalf("frame %d json: %v (%q)", i, err, frame)
			}
			if events[i]["type"] != wantTypes[i] {
				t.Fatalf("frame %d type = %v, want %s", i, events[i]["type"], wantTypes[i])
			}
		}
		handling := events[1]
		if len(handling) != 3 || handling["id"] != "handling-"+messageID.String() {
			t.Fatalf("data-handling envelope = %+v", handling)
		}
		data, ok := handling["data"].(map[string]any)
		if !ok || len(data) != 3 || data["mode"] != "human" ||
			data["conversation_id"] != conversationID.String() || data["message_id"] != messageID.String() {
			t.Fatalf("data-handling data = %+v", handling["data"])
		}
	}
}
