package agent

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"google.golang.org/adk/v2/session"

	"github.com/mrdan4es/lazel-agents/runtime/agentapi"
)

const (
	sessionMetaAuthor   = "lazel"
	sessionTitleKey     = "lazel.title"
	sessionArchivedKey  = "lazel.archived"
	sessionStatusActive = "regular"
	sessionStatusArchiv = "archived"
)

// ListSessions returns the stored sessions ordered from newest to oldest.
func (s *Service) ListSessions(ctx context.Context) ([]agentapi.SessionSummary, error) {
	resp, err := s.sessions.List(ctx, &session.ListRequest{
		AppName: s.appName,
		UserID:  adkUserID,
	})
	if err != nil {
		return nil, err
	}

	out := make([]agentapi.SessionSummary, 0, len(resp.Sessions))
	for _, listed := range resp.Sessions {
		if listed == nil {
			continue
		}
		full := listed
		got, err := s.sessions.Get(ctx, &session.GetRequest{
			AppName:   s.appName,
			UserID:    adkUserID,
			SessionID: listed.ID(),
		})
		if err != nil {
			if errors.Is(err, session.ErrNotFound) {
				continue
			}
			return nil, err
		}
		if got.Session != nil {
			full = got.Session
		}
		detail := buildSessionDetail(full)
		out = append(out, agentapi.SessionSummary{
			ID:        detail.ID,
			Title:     detail.Title,
			Status:    detail.Status,
			UpdatedAt: detail.UpdatedAt,
		})
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}

// GetSession returns a stored session with its messages.
func (s *Service) GetSession(ctx context.Context, sessionID string) (*agentapi.SessionDetail, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, agentapi.ErrSessionNotFound
	}
	got, err := s.sessions.Get(ctx, &session.GetRequest{
		AppName:   s.appName,
		UserID:    adkUserID,
		SessionID: sessionID,
	})
	if err != nil {
		if errors.Is(err, session.ErrNotFound) {
			return nil, agentapi.ErrSessionNotFound
		}
		return nil, err
	}
	if got.Session == nil {
		return nil, agentapi.ErrSessionNotFound
	}
	return buildSessionDetail(got.Session), nil
}

// CreateSession creates a new empty session. When sessionID is empty a new
// identifier is generated.
func (s *Service) CreateSession(ctx context.Context, sessionID string) (agentapi.SessionSummary, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		sessionID = newID("s")
	}
	unlock, err := s.acquireSession(ctx, sessionID)
	if err != nil {
		return agentapi.SessionSummary{}, err
	}
	defer unlock()

	resp, err := s.sessions.Create(ctx, &session.CreateRequest{
		AppName:   s.appName,
		UserID:    adkUserID,
		SessionID: sessionID,
	})
	if err != nil {
		return agentapi.SessionSummary{}, err
	}
	summary := agentapi.SessionSummary{
		ID:     sessionID,
		Status: sessionStatusActive,
	}
	if resp != nil && resp.Session != nil {
		summary.ID = resp.Session.ID()
		if updated := resp.Session.LastUpdateTime(); !updated.IsZero() {
			summary.UpdatedAt = updated
		}
	}
	if summary.UpdatedAt.IsZero() {
		summary.UpdatedAt = time.Now().UTC()
	}
	return summary, nil
}

// DeleteSession removes a session from storage. Missing sessions are ignored.
func (s *Service) DeleteSession(ctx context.Context, sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	unlock, err := s.acquireSession(ctx, sessionID)
	if err != nil {
		return err
	}
	defer unlock()

	err = s.sessions.Delete(ctx, &session.DeleteRequest{
		AppName:   s.appName,
		UserID:    adkUserID,
		SessionID: sessionID,
	})
	if errors.Is(err, session.ErrNotFound) {
		return nil
	}
	return err
}

// UpdateSessionMeta updates the session title and/or archived flag by
// appending a metadata-only event whose state delta is persisted by the
// configured ADK session.Service (in-memory or persistent).
func (s *Service) UpdateSessionMeta(ctx context.Context, sessionID string, patch agentapi.SessionMetaPatch) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return agentapi.ErrSessionNotFound
	}
	unlock, err := s.acquireSession(ctx, sessionID)
	if err != nil {
		return err
	}
	defer unlock()

	got, err := s.sessions.Get(ctx, &session.GetRequest{
		AppName:   s.appName,
		UserID:    adkUserID,
		SessionID: sessionID,
	})
	if err != nil {
		if errors.Is(err, session.ErrNotFound) {
			return agentapi.ErrSessionNotFound
		}
		return err
	}

	delta := map[string]any{}
	if patch.Title != nil {
		delta[sessionTitleKey] = strings.TrimSpace(*patch.Title)
	}
	if patch.Archived != nil {
		delta[sessionArchivedKey] = *patch.Archived
	}
	if len(delta) == 0 {
		return nil
	}

	ev := session.NewEvent(ctx, "")
	ev.Author = sessionMetaAuthor
	ev.Timestamp = time.Now().UTC()
	ev.Actions.StateDelta = delta
	if err := s.sessions.AppendEvent(ctx, got.Session, ev); err != nil {
		if errors.Is(err, session.ErrNotFound) {
			return agentapi.ErrSessionNotFound
		}
		return err
	}
	return nil
}

func buildSessionDetail(ses session.Session) *agentapi.SessionDetail {
	detail := &agentapi.SessionDetail{
		ID:        ses.ID(),
		Status:    sessionStatusActive,
		UpdatedAt: ses.LastUpdateTime(),
	}
	if state := ses.State(); state != nil {
		if v, err := state.Get(sessionTitleKey); err == nil {
			if title, ok := v.(string); ok {
				detail.Title = strings.TrimSpace(title)
			}
		}
		if v, err := state.Get(sessionArchivedKey); err == nil {
			switch archived := v.(type) {
			case bool:
				if archived {
					detail.Status = sessionStatusArchiv
				}
			case string:
				if strings.EqualFold(archived, "true") {
					detail.Status = sessionStatusArchiv
				}
			}
		}
	}

	detail.Messages = buildHistoryMessages(ses)
	if detail.Title == "" {
		detail.Title = deriveSessionTitle(detail.Messages)
	}
	return detail
}

type toolPartRef struct {
	msg *agentapi.SessionMessage
	idx int
}

type historyBuilder struct {
	messages              []*agentapi.SessionMessage
	assistantByInvocation map[string]*agentapi.SessionMessage
	currentAssistant      *agentapi.SessionMessage
	toolRefs              map[string]toolPartRef
	pendingCalls          map[string][]string
	nextToolID            int
}

func newHistoryBuilder() *historyBuilder {
	return &historyBuilder{
		assistantByInvocation: map[string]*agentapi.SessionMessage{},
		toolRefs:              map[string]toolPartRef{},
		pendingCalls:          map[string][]string{},
	}
}

func (b *historyBuilder) ensureAssistant(invocationID string, createdAt time.Time) *agentapi.SessionMessage {
	if invocationID != "" {
		if msg, ok := b.assistantByInvocation[invocationID]; ok {
			return msg
		}
	}
	if invocationID == "" && b.currentAssistant != nil {
		return b.currentAssistant
	}
	msg := &agentapi.SessionMessage{Role: "assistant"}
	if invocationID != "" {
		msg.ID = "assistant_" + invocationID
	} else {
		msg.ID = fmt.Sprintf("assistant_%d", len(b.messages)+1)
	}
	if !createdAt.IsZero() {
		msg.CreatedAt = createdAt
	}
	b.messages = append(b.messages, msg)
	if invocationID != "" {
		b.assistantByInvocation[invocationID] = msg
	} else {
		b.currentAssistant = msg
	}
	return msg
}

func (b *historyBuilder) resetCurrentAssistant() {
	b.currentAssistant = nil
}

func appendTextPart(msg *agentapi.SessionMessage, text string) {
	if text == "" {
		return
	}
	if n := len(msg.Parts); n > 0 && msg.Parts[n-1].Type == "text" {
		msg.Parts[n-1].Text += text
		return
	}
	msg.Parts = append(msg.Parts, agentapi.SessionPart{Type: "text", Text: text})
}

func (b *historyBuilder) appendToolCall(msg *agentapi.SessionMessage, callID, name string, args map[string]any) {
	if callID == "" {
		b.nextToolID++
		callID = fmt.Sprintf("call_%d", b.nextToolID)
	}
	b.pendingCalls[name] = append(b.pendingCalls[name], callID)
	idx := len(msg.Parts)
	msg.Parts = append(msg.Parts, agentapi.SessionPart{
		Type:       "tool-call",
		ToolCallID: callID,
		ToolName:   name,
		Args:       args,
	})
	b.toolRefs[callID] = toolPartRef{msg: msg, idx: idx}
}

func (b *historyBuilder) takePendingID(name, id string) string {
	ids := b.pendingCalls[name]
	if id != "" {
		for i, pending := range ids {
			if pending == id {
				b.pendingCalls[name] = append(ids[:i], ids[i+1:]...)
				break
			}
		}
		return id
	}
	if len(ids) > 0 {
		id = ids[0]
		b.pendingCalls[name] = ids[1:]
		return id
	}
	return ""
}

func (b *historyBuilder) applyToolResult(name, id string, response map[string]any) {
	callID := b.takePendingID(name, id)
	if callID == "" {
		return
	}
	ref, ok := b.toolRefs[callID]
	if !ok {
		return
	}
	part := &ref.msg.Parts[ref.idx]
	part.Result = response
	part.IsError = functionResponseIsError(response)
}

func buildHistoryMessages(ses session.Session) []agentapi.SessionMessage {
	b := newHistoryBuilder()
	for ev := range ses.Events().All() {
		if ev == nil || ev.Content == nil || ev.Author == sessionMetaAuthor {
			continue
		}
		parts := ev.Content.Parts
		if len(parts) == 0 {
			continue
		}

		hasResponse := false
		hasOtherContent := false
		for _, part := range parts {
			if part == nil {
				continue
			}
			if part.FunctionResponse != nil {
				hasResponse = true
				continue
			}
			if part.FunctionCall != nil || (part.Text != "" && !part.Thought) {
				hasOtherContent = true
			}
		}
		if hasResponse {
			for _, part := range parts {
				if part == nil || part.FunctionResponse == nil {
					continue
				}
				resp := part.FunctionResponse
				b.applyToolResult(resp.Name, resp.ID, resp.Response)
			}
			if !hasOtherContent {
				continue
			}
		}

		if ev.Author == "user" {
			var texts []string
			for _, part := range parts {
				if part != nil && part.Text != "" && !part.Thought {
					texts = append(texts, part.Text)
				}
			}
			if len(texts) == 0 {
				continue
			}
			msg := &agentapi.SessionMessage{
				ID:        "user_" + eventID(ev, len(b.messages)+1),
				Role:      "user",
				Parts:     []agentapi.SessionPart{{Type: "text", Text: strings.Join(texts, "")}},
				CreatedAt: ev.Timestamp,
			}
			b.messages = append(b.messages, msg)
			b.resetCurrentAssistant()
			continue
		}

		var msg *agentapi.SessionMessage
		for _, part := range parts {
			if part == nil {
				continue
			}
			if part.Thought {
				continue
			}
			if part.Text == "" && part.FunctionCall == nil {
				continue
			}
			if msg == nil {
				msg = b.ensureAssistant(ev.InvocationID, ev.Timestamp)
			}
			if part.Text != "" {
				appendTextPart(msg, part.Text)
			}
			if part.FunctionCall != nil {
				b.appendToolCall(msg, part.FunctionCall.ID, part.FunctionCall.Name, part.FunctionCall.Args)
			}
		}
	}

	out := make([]agentapi.SessionMessage, 0, len(b.messages))
	for _, msg := range b.messages {
		if msg == nil || len(msg.Parts) == 0 {
			continue
		}
		out = append(out, *msg)
	}
	return out
}

func eventID(ev *session.Event, fallback int) string {
	if ev != nil && ev.ID != "" {
		return ev.ID
	}
	return fmt.Sprintf("%d", fallback)
}

func deriveSessionTitle(messages []agentapi.SessionMessage) string {
	for _, msg := range messages {
		if msg.Role != "user" {
			continue
		}
		for _, part := range msg.Parts {
			if part.Type != "text" || strings.TrimSpace(part.Text) == "" {
				continue
			}
			text := strings.TrimSpace(part.Text)
			if i := strings.IndexByte(text, '\n'); i >= 0 {
				text = strings.TrimSpace(text[:i])
			}
			runes := []rune(text)
			if len(runes) > 60 {
				text = string(runes[:60]) + "…"
			}
			return text
		}
	}
	return ""
}

func functionResponseIsError(response map[string]any) bool {
	if response == nil {
		return false
	}
	value, ok := response["error"]
	if !ok || value == nil {
		return false
	}
	if text, ok := value.(string); ok {
		return strings.TrimSpace(text) != ""
	}
	return true
}
