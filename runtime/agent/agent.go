// Package agent wires the Google ADK v2 agent, model, runner and tools.
package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"

	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model/openaimodel"
	adkrun "google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	"github.com/mrdan4es/lazel-agents/runtime/agentapi"
	"github.com/mrdan4es/lazel-agents/runtime/config"
	"github.com/mrdan4es/lazel-agents/runtime/lazeltool"
	"github.com/mrdan4es/lazel-agents/runtime/runcontext"
	"github.com/mrdan4es/lazel-agents/runtime/zlog"
)

const adkUserID = "user"

// Service runs agent turns using ADK runner and sessions.
type Service struct {
	appName  string
	runner   *adkrun.Runner
	sessions session.Service
	model    string
	limits   config.LimitsConfig
	log      *zlog.Logger
	locks    sync.Map // sessionID -> *sessionLock
}

type sessionLock struct {
	ch chan struct{}
}

func newSessionLock() *sessionLock {
	ch := make(chan struct{}, 1)
	ch <- struct{}{}
	return &sessionLock{ch: ch}
}

// New builds an ADK LLM agent with the given model name, instruction and
// tools and wraps it in a runner. If sessions is nil, an in-memory session
// service is used.
func New(
	ctx context.Context,
	agentName string,
	description string,
	instruction string,
	modelName string,
	modelCfg config.ModelConfig,
	limits config.LimitsConfig,
	tools []tool.Tool,
	sessions session.Service,
	log *zlog.Logger,
) (*Service, error) {
	name := strings.TrimSpace(modelName)
	if name == "" {
		return nil, fmt.Errorf("model name is required")
	}
	// Model in "<provider>/<model>" format; MVP supports openai/<model>.
	if i := strings.Index(name, "/"); i >= 0 {
		provider := name[:i]
		if provider != "openai" {
			return nil, fmt.Errorf("unsupported model provider %q (MVP supports openai)", provider)
		}
		name = name[i+1:]
	}

	llm, err := openaimodel.NewModel(ctx, name, &openaimodel.ClientConfig{
		APIKey:  modelCfg.APIKey,
		BaseURL: modelCfg.BaseURL,
		API:     openaimodel.APIChatCompletions,
	})
	if err != nil {
		return nil, fmt.Errorf("create model %q: %w", name, err)
	}

	root, err := llmagent.New(llmagent.Config{
		Name:        agentName,
		Description: description,
		Model:       llm,
		Instruction: instruction,
		Tools:       tools,
	})
	if err != nil {
		return nil, fmt.Errorf("create ADK agent: %w", err)
	}

	if sessions == nil {
		sessions = session.InMemoryService()
	}
	runner, err := adkrun.New(adkrun.Config{
		AppName:           agentName,
		Agent:             root,
		SessionService:    sessions,
		AutoCreateSession: true,
	})
	if err != nil {
		return nil, fmt.Errorf("create ADK runner: %w", err)
	}

	return &Service{
		appName:  agentName,
		runner:   runner,
		sessions: sessions,
		model:    name,
		limits:   limits,
		log:      log,
	}, nil
}

// Model returns the resolved model name.
func (s *Service) Model() string { return s.model }

// Run executes one turn and returns the final output and run artifacts.
func (s *Service) Run(ctx context.Context, req agentapi.Request) (agentapi.Result, error) {
	return s.execute(ctx, req, false, nil)
}

// RunStream executes one turn and calls onDelta for each streamed text delta.
func (s *Service) RunStream(ctx context.Context, req agentapi.Request, onDelta func(delta string)) (agentapi.Result, error) {
	var onEvent func(agentapi.StreamEvent)
	if onDelta != nil {
		onEvent = func(ev agentapi.StreamEvent) {
			if ev.Type == agentapi.StreamDelta {
				onDelta(ev.Delta)
			}
		}
	}
	return s.execute(ctx, req, true, onEvent)
}

// RunStreamEvents executes one turn and emits text deltas plus structured
// tool call/result events.
func (s *Service) RunStreamEvents(ctx context.Context, req agentapi.Request, onEvent func(agentapi.StreamEvent)) (agentapi.Result, error) {
	return s.execute(ctx, req, true, onEvent)
}

func (s *Service) execute(ctx context.Context, req agentapi.Request, stream bool, onEvent func(agentapi.StreamEvent)) (agentapi.Result, error) {
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		sessionID = newID("s")
	}
	unlock, err := s.acquireSession(ctx, sessionID)
	if err != nil {
		return agentapi.Result{SessionID: sessionID}, err
	}
	defer unlock()

	runID := newID("r")
	rc := runcontext.New(runID, sessionID, req.Principal, req.Metadata)
	ctx = runcontext.With(ctx, rc)
	if s.limits.MaxToolCalls > 0 {
		ctx = lazeltool.WithToolCallBudget(ctx, s.limits.MaxToolCalls)
	}

	msg := genai.NewContentFromText(req.Input, genai.RoleUser)
	runCfg := adkagent.RunConfig{StreamingMode: adkagent.StreamingModeNone}
	if stream {
		runCfg.StreamingMode = adkagent.StreamingModeSSE
	}
	if s.limits.MaxModelCalls > 0 {
		runCfg.MaxLLMCalls = s.limits.MaxModelCalls
	}

	emit := func(ev agentapi.StreamEvent) {
		if onEvent != nil {
			onEvent(ev)
		}
	}
	emitText := func(delta string) {
		if delta == "" {
			return
		}
		emit(agentapi.StreamEvent{Type: agentapi.StreamDelta, Delta: delta})
	}

	nextCallID := 0
	pendingCalls := map[string][]string{}
	appendPending := func(name, id string) {
		pendingCalls[name] = append(pendingCalls[name], id)
	}
	takePending := func(name, id string) string {
		ids := pendingCalls[name]
		if id != "" {
			for i, pending := range ids {
				if pending == id {
					pendingCalls[name] = append(ids[:i], ids[i+1:]...)
					break
				}
			}
			return id
		}
		if len(ids) > 0 {
			id = ids[0]
			pendingCalls[name] = ids[1:]
			return id
		}
		nextCallID++
		return fmt.Sprintf("call_%d", nextCallID)
	}

	var partialAccumulated string
	var finalText string
	emittedPartialForResponse := false
	for ev, err := range s.runner.Run(ctx, adkUserID, sessionID, msg, runCfg) {
		if err != nil {
			return agentapi.Result{SessionID: sessionID, Artifacts: rc.Artifacts()}, err
		}
		if ev == nil {
			continue
		}
		if ev.Partial {
			// ADK partial events carry accumulated content; emit only the
			// newly added suffix as a delta.
			if text := contentText(ev); text != "" {
				delta := text
				if strings.HasPrefix(text, partialAccumulated) {
					delta = text[len(partialAccumulated):]
				}
				partialAccumulated = text
				if delta != "" {
					emitText(delta)
					emittedPartialForResponse = true
				}
			}
			continue
		}

		hasToolEvent := false
		for call := range ev.FunctionCalls() {
			if call == nil {
				continue
			}
			hasToolEvent = true
			callID := call.ID
			if callID == "" {
				nextCallID++
				callID = fmt.Sprintf("call_%d", nextCallID)
			}
			appendPending(call.Name, callID)
			emit(agentapi.StreamEvent{
				Type: agentapi.StreamToolCall,
				ToolCall: &agentapi.ToolCall{
					ID:   callID,
					Name: call.Name,
					Args: call.Args,
				},
			})
		}
		for resp := range ev.FunctionResponses() {
			if resp == nil {
				continue
			}
			hasToolEvent = true
			callID := takePending(resp.Name, resp.ID)
			emit(agentapi.StreamEvent{
				Type: agentapi.StreamToolResult,
				ToolResult: &agentapi.ToolResult{
					ID:      callID,
					Name:    resp.Name,
					Result:  resp.Response,
					IsError: functionResponseIsError(resp.Response),
				},
			})
		}
		if hasToolEvent {
			// Intermediate tool event; reset accumulated text so it does not
			// leak into the final answer.
			partialAccumulated = ""
			emittedPartialForResponse = false
			continue
		}
		if ev.IsFinalResponse() {
			text := strings.TrimSpace(contentText(ev))
			if text != "" {
				finalText = text
				if !emittedPartialForResponse {
					emitText(text)
				} else if partialAccumulated != "" && strings.HasPrefix(text, partialAccumulated) {
					if rest := strings.TrimSpace(text[len(partialAccumulated):]); rest != "" {
						emitText(rest)
					}
				}
			}
		}
	}

	output := finalText
	if output == "" {
		output = strings.TrimSpace(partialAccumulated)
	}
	return agentapi.Result{
		Output:    output,
		SessionID: sessionID,
		Artifacts: rc.Artifacts(),
	}, nil
}

// ResetSession deletes an ADK session. It is safe to call from a plugin after
// a transport-level /reset command.
func (s *Service) ResetSession(ctx context.Context, sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	unlock, err := s.acquireSession(ctx, sessionID)
	if err != nil {
		return err
	}
	defer unlock()
	return s.sessions.Delete(ctx, &session.DeleteRequest{
		AppName:   s.appName,
		UserID:    adkUserID,
		SessionID: sessionID,
	})
}

func (s *Service) acquireSession(ctx context.Context, key string) (func(), error) {
	v, _ := s.locks.LoadOrStore(key, newSessionLock())
	l := v.(*sessionLock)
	select {
	case <-l.ch:
		return func() { l.ch <- struct{}{} }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func hasFunctionCall(ev *session.Event) bool {
	if ev == nil || ev.Content == nil {
		return false
	}
	for _, p := range ev.Content.Parts {
		if p != nil && p.FunctionCall != nil {
			return true
		}
	}
	return false
}

func contentText(ev *session.Event) string {
	if ev == nil || ev.Content == nil {
		return ""
	}
	var b strings.Builder
	for _, p := range ev.Content.Parts {
		if p != nil && p.Text != "" && !p.Thought {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

func newID(prefix string) string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}
