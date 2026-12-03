package agent_gateway

import "encoding/json"

// FrontendEvent follows the AI SDK UI Message Stream v1 wire shape. Go emits
// only safe status/data events from the runtime; hidden reasoning is dropped.
type FrontendEvent struct {
	Type      string          `json:"type"`
	ID        string          `json:"id,omitempty"`
	Delta     string          `json:"delta,omitempty"`
	Data      json.RawMessage `json:"data,omitempty"`
	Transient bool            `json:"transient,omitempty"`
	ErrorText string          `json:"errorText,omitempty"`
}

type FrontendTranslator struct {
	textID      string
	textStarted bool
	textEnded   bool
	sourcesSent bool
	terminal    bool
}

func NewFrontendTranslator(runID string) *FrontendTranslator {
	return &FrontendTranslator{textID: runID}
}

func (t *FrontendTranslator) Translate(event Event) []FrontendEvent {
	if t.terminal {
		return nil
	}
	switch event.EventType {
	case "run.started":
		return []FrontendEvent{{Type: "start"}}
	case "agent.started":
		return t.statusEvent("Asisten sedang memproses pertanyaan.")
	case "agent.status":
		return t.statusEvent("Asisten sedang menyiapkan jawaban.")
	case "tool.started":
		return t.statusEvent("Mencari informasi yang relevan.")
	case "tool.completed":
		return t.statusEvent("Informasi telah diperiksa.")
	case "message.delta":
		if event.ContentDelta == "" {
			return nil
		}
		if !t.textStarted {
			t.textStarted = true
			return []FrontendEvent{{Type: "text-start", ID: t.textID}, {Type: "text-delta", ID: t.textID, Delta: event.ContentDelta}}
		}
		return []FrontendEvent{{Type: "text-delta", ID: t.textID, Delta: event.ContentDelta}}
	case "message.completed":
		events := make([]FrontendEvent, 0, 2)
		if t.textStarted && !t.textEnded {
			t.textEnded = true
			events = append(events, FrontendEvent{Type: "text-end", ID: t.textID})
		}
		events = append(events, t.sourceEvent(event.Evidence)...)
		return events
	case "run.completed":
		events := make([]FrontendEvent, 0, 3)
		if t.textStarted && !t.textEnded {
			t.textEnded = true
			events = append(events, FrontendEvent{Type: "text-end", ID: t.textID})
		}
		events = append(events, t.sourceEvent(event.Evidence)...)
		t.terminal = true
		return append(events, FrontendEvent{Type: "finish"})
	case "run.failed":
		return t.Fail("The assistant could not complete this request.")
	case "run.cancelled":
		return t.Fail("The assistant request was cancelled.")
	default:
		return nil
	}
}

func (t *FrontendTranslator) Fail(message string) []FrontendEvent {
	if t.terminal {
		return nil
	}
	events := make([]FrontendEvent, 0, 2)
	if t.textStarted && !t.textEnded {
		t.textEnded = true
		events = append(events, FrontendEvent{Type: "text-end", ID: t.textID})
	}
	t.terminal = true
	return append(events, FrontendEvent{Type: "error", ErrorText: message})
}

func (t *FrontendTranslator) sourceEvent(evidence []Evidence) []FrontendEvent {
	if t.sourcesSent || len(evidence) == 0 {
		return nil
	}
	t.sourcesSent = true
	data, _ := json.Marshal(map[string]any{"sources": evidence})
	return []FrontendEvent{{Type: "data-sources", ID: "sources-" + t.textID, Data: data}}
}

func (t *FrontendTranslator) statusEvent(message string) []FrontendEvent {
	data, _ := json.Marshal(map[string]string{"message": message})
	return []FrontendEvent{{Type: "data-status", ID: "status-" + t.textID, Data: data, Transient: true}}
}
