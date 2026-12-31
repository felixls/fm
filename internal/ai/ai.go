// Package ai provides pluggable LLM backends for fm's AI panel: an
// OpenAI-compatible streaming client, a generic command client (for
// wrappers around any CLI), a best-effort on-disk cache, and the directory
// context builder that gives the model project-wide context.
package ai

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"
)

// Turn is one Q&A exchange in the AI panel transcript.
type Turn struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// Caps on the wire-side replay of the Q&A transcript: a long session would
// otherwise resend every past answer with each request.
const (
	// MaxHistoryTurns caps how many previous exchanges are replayed.
	MaxHistoryTurns = 12
	// MaxHistoryBytes caps their combined size.
	MaxHistoryBytes = 64 * 1024
	// MaxPromptBytes budgets the assembled user message: every section has a
	// cap of its own, but their sum still has to fit a backend's window, so
	// the lowest-priority background is dropped until the prompt fits.
	MaxPromptBytes = 256 * 1024
)

// TrimHistory keeps the most recent turns within MaxHistoryTurns and
// MaxHistoryBytes (the newest one always); the transcript keeps showing all.
func TrimHistory(history []Turn) []Turn {
	budget := MaxHistoryBytes
	used := 0
	start := len(history)
	for i := len(history) - 1; i >= 0 && len(history)-i <= MaxHistoryTurns; i-- {
		size := len(history[i].Question) + len(history[i].Answer)
		if used+size > budget && len(history)-i > 1 {
			break
		}
		used += size
		start = i
	}
	return history[start:]
}

// Request carries everything a backend needs to produce an explanation.
type Request struct {
	Question   string `json:"question"`    // empty for the initial "explain this" request
	History    []Turn `json:"history"`     // previous Q&A exchanges for the same subject
	Path       string `json:"path"`        // absolute path of the file (or directory) being explained
	Content    string `json:"content"`     // file content, already capped
	DirContext string `json:"dir_context"` // shared context for the containing directory
	Project    string `json:"project"`     // repo layout tree + README (repo-wide context)
	Related    string `json:"related"`     // files whose names match words in the question
	Partials   string `json:"partials"`    // per-batch answers to consolidate (batched sessions)
	Cwd        string `json:"cwd"`         // directory of Path
	Memento    string `json:"memento"`     // one-line note about the Memento KB when configured
}

// Client is a pluggable LLM backend.
type Client interface {
	// ID identifies the backend in cache keys; two different backends must
	// never share cache entries.
	ID() string
	// Explain streams markdown chunks through onChunk and returns the full
	// markdown text.
	Explain(ctx context.Context, req Request, onChunk func(string)) (string, error)
}

const (
	defaultURL     = "http://localhost:8080/v1"
	defaultModel   = "default"
	defaultTimeout = 120 * time.Second
	secretName     = ""
)

// systemPrompt instructs every backend about the expected answer format.
const systemPrompt = `You are fm's code explainer, running inside a terminal file manager.
Answer in GitHub-flavored markdown, concise but complete.

The subject to explain is the file or directory under "## Subject"; the
other sections are background — begin with the subject itself, not with a
project overview.

For an initial explanation of a file or directory cover:
- What the code does and why (its role in the project).
- For each significant function: a one-line purpose, and its callers and
  callees when they can be determined from the provided context.

For a question, answer it directly using the file, directory, project
layout and related-files context provided.
Do not pad with filler; prefer short sections, bullet lists and code
references over prose walls.

When the request carries partial answers (sections headed
"## Partial answer"), they are per-batch explanations of the same
subject: consolidate them into a single answer rather than repeating them.`

// FromEnv builds a Client from environment variables:
//
//	FM_AI_CMD       command backend (overrides everything below when set)
//	FM_AI_URL       OpenAI-compatible base URL (default: http://localhost:8080/v1)
//	FM_AI_API_KEY   bearer key (default: empty — servers that need no key work as-is)
//	FM_AI_MODEL     model name (default: default)
//	FM_AI_TIMEOUT   per-request timeout (default: 120s)
//
//	MEMENTO_URL     enables the Memento memory tools on the OpenAI backend
//	MEMENTO_API_KEY bearer key for the memory API (default: `secret MEMENTO_API_KEY`)
func FromEnv() (Client, error) {
	if cmd := strings.TrimSpace(os.Getenv("FM_AI_CMD")); cmd != "" {
		return NewCommandClient(cmd), nil
	}

	baseURL := strings.TrimSpace(os.Getenv("FM_AI_URL"))
	if baseURL == "" {
		baseURL = defaultURL
	}
	modelName := strings.TrimSpace(os.Getenv("FM_AI_MODEL"))
	if modelName == "" {
		modelName = defaultModel
	}
	timeout := defaultTimeout
	if v := strings.TrimSpace(os.Getenv("FM_AI_TIMEOUT")); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return nil, fmt.Errorf("ai: invalid FM_AI_TIMEOUT %q: %w", v, err)
		}
		timeout = d
	}

	var memento *Memento
	if url := strings.TrimSpace(os.Getenv("MEMENTO_URL")); url != "" {
		memento = NewMemento(url, strings.TrimSpace(os.Getenv("MEMENTO_API_KEY")))
	}

	return NewOpenAIClient(Options{
		BaseURL: baseURL,
		APIKey:  strings.TrimSpace(os.Getenv("FM_AI_API_KEY")),
		Secret:  secretName,
		Model:   modelName,
		Timeout: timeout,
		Memento: memento,
	}), nil
}

// chatMessage is one message in a chat-completions conversation. ToolCalls
// and ToolCallID carry the function-calling protocol (assistant tool calls
// and their results); both are omitted for plain messages.
type chatMessage struct {
	Role       string         `json:"role"`
	Content    string         `json:"content"`
	ToolCalls  []chatToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

// chatToolCall is one function call in an assistant message.
type chatToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function chatToolCallFunc `json:"function"`
}

// chatToolCallFunc is the call payload: the function name and its JSON
// arguments.
type chatToolCallFunc struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// buildMessages assembles the chat conversation for a request: the system
// prompt, the Q&A history, and a final user message carrying the context.
// The user message is budgeted by MaxPromptBytes: when the sections overflow
// it, the lowest-priority background (question-related files, then the
// project layout, then the directory context) is dropped whole.
func buildMessages(req Request) []chatMessage {
	var sb strings.Builder
	sb.WriteString("Working directory: ")
	sb.WriteString(req.Cwd)
	sb.WriteString("\n")

	if req.Path != "" {
		sb.WriteString("\n## Subject: ")
		sb.WriteString(req.Path)
		sb.WriteString("\n")
		if req.Content != "" {
			sb.WriteString("```\n")
			sb.WriteString(req.Content)
			sb.WriteString("\n```\n")
		}
	}
	if req.Partials != "" {
		sb.WriteString("\n")
		sb.WriteString(req.Partials)
		sb.WriteString("\n")
	}
	subject := sb.String()

	sections := []string{subject}
	if req.Question != "" {
		sections = append(sections, "\n## Question\n"+req.Question+"\n")
	}
	if req.DirContext != "" {
		sections = append(sections, "\n"+req.DirContext+"\n")
	}
	if req.Project != "" {
		sections = append(sections, "\n"+req.Project+"\n")
	}
	if req.Related != "" {
		sections = append(sections, "\n"+req.Related+"\n")
	}

	// Drop from the lowest priority (last in the slice) until the budget fits.
	total := 0
	for _, s := range sections {
		total += len(s)
	}
	over := total - MaxPromptBytes
	keep := make([]bool, len(sections))
	for i := range keep {
		keep[i] = true
	}
	for i := len(sections) - 1; i >= 0 && over > 0; i-- {
		if keep[i] {
			keep[i] = false
			over -= len(sections[i])
		}
	}

	var user strings.Builder
	for i, s := range sections {
		if keep[i] {
			user.WriteString(s)
		}
	}

	msgs := make([]chatMessage, 0, 2*len(req.History)+1)
	msgs = append(msgs, chatMessage{Role: "system", Content: systemPrompt})
	for _, t := range req.History {
		msgs = append(msgs,
			chatMessage{Role: "user", Content: t.Question},
			chatMessage{Role: "assistant", Content: t.Answer})
	}
	return append(msgs, chatMessage{Role: "user", Content: user.String()})
}
