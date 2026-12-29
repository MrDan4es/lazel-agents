// Package agent wires the Google ADK v2 agent, model, runner and tools.
package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"

	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model/openaimodel"
	adkrun "google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	"github.com/mrdan4es/lazel-agents/runtime/config"
	"github.com/mrdan4es/lazel-agents/runtime/lazeltool"
	"github.com/mrdan4es/lazel-agents/runtime/zlog"
)

// Service runs one agent turn using ADK runner and in-memory sessions.
type Service struct {
	runner   *adkrun.Runner
	sessions session.Service
	model    string
	limits   config.LimitsConfig
	log      *zlog.Logger
}

// New builds an ADK LLM agent with the given model name, instruction and
// tools and wraps it in a runner with an in-memory session service.
func New(
	ctx context.Context,
	agentName string,
	description string,
	instruction string,
	modelName string,
	modelCfg config.ModelConfig,
	limits config.LimitsConfig,
	tools []tool.Tool,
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

	sessions := session.InMemoryService()
	runner, err := adkrun.New(adkrun.Config{
		AppName:           agentName,
		Agent:             root,
		SessionService:    sessions,
		AutoCreateSession: true,
	})
	if err != nil {
		return nil, fmt.Errorf("create ADK runner: %w", err)
	}

	return &Service{runner: runner, sessions: sessions, model: name, limits: limits, log: log}, nil
}

// Model returns the resolved model name.
func (s *Service) Model() string { return s.model }

// Run executes one turn and returns the final text. An empty sessionID
// creates a new ephemeral in-memory session; the returned id is used by the
// caller for subsequent turns in the same process.
func (s *Service) Run(ctx context.Context, input, sessionID string) (string, string, error) {
	var output string
	resolvedSessionID, err := s.RunStream(ctx, input, sessionID, func(delta string) {
		output += delta
	})
	if err != nil {
		return "", resolvedSessionID, err
	}
	return output, resolvedSessionID, nil
}

// RunStream executes one turn and calls onDelta for each streamed text delta
// (accumulated text is passed as delta). It returns the final session ID.
func (s *Service) RunStream(ctx context.Context, input, sessionID string, onDelta func(delta string)) (string, error) {
	if strings.TrimSpace(sessionID) == "" {
		sessionID = newSessionID()
	}
	if s.limits.MaxToolCalls > 0 {
		ctx = lazeltool.WithToolCallBudget(ctx, s.limits.MaxToolCalls)
	}

	msg := genai.NewContentFromText(input, genai.RoleUser)
	runCfg := adkagent.RunConfig{StreamingMode: adkagent.StreamingModeSSE}
	if s.limits.MaxModelCalls > 0 {
		runCfg.MaxLLMCalls = s.limits.MaxModelCalls
	}

	var accumulated string
	for ev, err := range s.runner.Run(ctx, "user", sessionID, msg, runCfg) {
		if err != nil {
			return sessionID, err
		}
		if ev == nil {
			continue
		}
		if ev.Partial {
			// ADK partial events carry accumulated content; emit only the
			// newly added suffix as a delta.
			if text := contentText(ev); text != "" {
				delta := text
				if strings.HasPrefix(text, accumulated) {
					delta = text[len(accumulated):]
				}
				accumulated = text
				if delta != "" && onDelta != nil {
					onDelta(delta)
				}
			}
			continue
		}
		if hasFunctionCall(ev) {
			// Intermediate tool-call event; reset accumulated text so it does
			// not leak into the final answer.
			accumulated = ""
			continue
		}
		if ev.IsFinalResponse() {
			text := strings.TrimSpace(contentText(ev))
			if text != "" && onDelta != nil && strings.TrimSpace(accumulated) != text {
				// Non-streaming model: no partial events were emitted; emit
				// the final text (or remainder) as a delta.
				if strings.TrimSpace(accumulated) == "" {
					onDelta(text)
				} else if strings.HasPrefix(text, accumulated) {
					if rest := strings.TrimSpace(text[len(accumulated):]); rest != "" {
						onDelta(rest)
					}
				}
			}
		}
	}
	return sessionID, nil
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

func newSessionID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "s_" + hex.EncodeToString(b[:])
}


