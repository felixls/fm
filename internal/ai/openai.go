package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// errHTTPStatus marks non-200 responses from the server.
var errHTTPStatus = errors.New("http error status")

// Options configures the OpenAI-compatible client.
type Options struct {
	BaseURL string        // e.g. http://localhost:8080/v1
	APIKey  string        // bearer token; when empty, resolved via Secret
	Secret  string        // secret name passed to the `secret` command
	Model   string        // model name or alias
	Timeout time.Duration // per-request timeout
	// Memento, when non-nil, exposes the Memento memory tools: every chat
	// request carries their schemas and the client runs a bounded tool-call
	// loop until the model answers.
	Memento *Memento
}

// OpenAIClient streams chat completions from an OpenAI-compatible server.
type OpenAIClient struct {
	opts Options
	http *http.Client

	keyOnce sync.Once
	key     string
	keyErr  error
}

// NewOpenAIClient creates a client for the given options.
func NewOpenAIClient(opts Options) *OpenAIClient {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	return &OpenAIClient{
		opts: opts,
		http: &http.Client{Timeout: timeout},
	}
}

// ID implements Client. The memento suffix keeps cached answers from
// mixing tool-enabled and tool-less runs.
func (c *OpenAIClient) ID() string {
	id := "openai:" + c.opts.BaseURL + ":" + c.opts.Model
	if c.opts.Memento != nil {
		id += "+memento"
	}
	return id
}

// apiKey returns the bearer token, resolved lazily and cached for the
// process lifetime: the configured APIKey wins; otherwise, when a secret
// name is set, `secret <name>` provides one; with neither, the key stays
// empty so keyless servers work as-is.
func (c *OpenAIClient) apiKey() (string, error) {
	c.keyOnce.Do(func() {
		if c.opts.APIKey != "" {
			c.key = c.opts.APIKey
			return
		}
		name := c.opts.Secret
		if name == "" {
			name = secretName
		}
		if name == "" {
			return
		}
		out, err := exec.Command("secret", name).Output() //nolint:noctx // quick credential fetch
		if err != nil {
			c.keyErr = fmt.Errorf("resolve %s: %w", name, err)
			return
		}
		c.key = strings.TrimSpace(string(out))
	})
	return c.key, c.keyErr
}

// maxToolRounds caps the tool-call rounds per explanation: enough for a few
// searches without letting a stuck model loop forever.
const maxToolRounds = 4

// mementoToolPrompt extends the system prompt when the Memento KB tools are
// configured.
const mementoToolPrompt = `

## Memento knowledge base

A personal knowledge base (Memento) is reachable through five tools:
- memory_query: LLM-synthesized answer from stored knowledge — the default
  for retrieving content.
- memory_search: raw ranked hits (paths/snippets) for discovery.
- memory_get: full concept content by path.
- memory_add / memory_update: persist new knowledge or corrections — they
  queue asynchronously and are not visible immediately.

Use them when the provided context is not enough (project history, earlier
decisions, user preferences). After answering, if the knowledge base lacks a
concept that would help future explanations of this project — a new
convention, decision or architecture note — call memory_add once, with a
suggested_path such as /projects/<repo>.md. Do not call tools when the
provided context already answers the question and nothing new was learned.`

// Explain implements Client by streaming /chat/completions SSE deltas. With
// a Memento client configured it declares the memory tools and runs a
// bounded tool-call loop: tool calls are dispatched, their results appended
// to the conversation, and the request repeated until the model answers.
// Tool activity streams as ephemeral status lines through onChunk (they are
// not part of the returned text, so transcript and cache stay clean).
func (c *OpenAIClient) Explain(ctx context.Context, req Request, onChunk func(string)) (string, error) {
	msgs := buildMessages(req)
	if c.opts.Memento != nil {
		msgs[0].Content += mementoToolPrompt
	}

	var content string
	for round := 0; ; round++ {
		payload := map[string]any{
			"model":    c.opts.Model,
			"messages": msgs,
			"stream":   true,
		}
		if c.opts.Memento != nil && round < maxToolRounds {
			payload["tools"] = mementoTools()
		}
		got, calls, err := c.stream(ctx, payload, onChunk)
		if err != nil {
			return content, err
		}
		// Content accumulates across rounds: the model may answer and then
		// queue a memory_add in the same turn — the answer must survive the
		// tool round instead of being replaced by the (often empty) follow-up.
		if got != "" {
			if content != "" {
				content += "\n\n"
			}
			content += got
		}
		if len(calls) == 0 || round >= maxToolRounds {
			return content, nil
		}
		msgs = append(msgs, chatMessage{Role: "assistant", ToolCalls: calls})
		for _, tc := range calls {
			onChunk("\n> 🧠 " + tc.Function.Name + "…\n")
			result, derr := c.opts.Memento.Dispatch(ctx, tc.Function.Name, tc.Function.Arguments)
			if derr != nil {
				result = tc.Function.Name + " failed: " + derr.Error()
			}
			msgs = append(msgs, chatMessage{Role: "tool", ToolCallID: tc.ID, Content: result})
		}
	}
}

// stream sends one chat-completions request and consumes its SSE stream,
// returning the concatenated content and any tool calls the model emitted.
func (c *OpenAIClient) stream(ctx context.Context, payload map[string]any, onChunk func(string)) (string, []chatToolCall, error) {
	key, err := c.apiKey()
	if err != nil {
		return "", nil, err
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return "", nil, fmt.Errorf("ai: encode request: %w", err)
	}

	url := strings.TrimRight(c.opts.BaseURL, "/") + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return "", nil, fmt.Errorf("ai: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if key != "" {
		httpReq.Header.Set("Authorization", "Bearer "+key)
	}

	resp, err := c.http.Do(httpReq) //nolint:noctx // context travels in httpReq
	if err != nil {
		return "", nil, fmt.Errorf("ai: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", nil, fmt.Errorf("ai: %w: %s: %s", errHTTPStatus, resp.Status, strings.TrimSpace(string(data)))
	}

	return c.readSSE(resp.Body, onChunk)
}

// sseChunk is the subset of a chat-completions delta we care about.
type sseChunk struct {
	Choices []struct {
		Delta struct {
			Content   string             `json:"content"`
			ToolCalls []sseToolCallDelta `json:"tool_calls"`
		} `json:"delta"`
	} `json:"choices"`
}

// sseToolCallDelta is one fragment of a streamed tool call: OpenAI splits
// the id, name and arguments across deltas, keyed by index.
type sseToolCallDelta struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// readSSE consumes an SSE stream, emitting delta contents through onChunk
// until the [DONE] sentinel or EOF, and returns the concatenated text plus
// any tool calls the model emitted.
func (c *OpenAIClient) readSSE(r io.Reader, onChunk func(string)) (string, []chatToolCall, error) {
	var sb strings.Builder
	var calls []chatToolCall
	pos := map[int]int{} // tool-call index → position in calls
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024) //nolint:mnd // allow long deltas
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var chunk sseChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue // skip keep-alives / partial frames
		}
		for _, ch := range chunk.Choices {
			if ch.Delta.Content != "" {
				sb.WriteString(ch.Delta.Content)
				onChunk(ch.Delta.Content)
			}
			for _, d := range ch.Delta.ToolCalls {
				p, ok := pos[d.Index]
				if !ok {
					p = len(calls)
					pos[d.Index] = p
					calls = append(calls, chatToolCall{Type: "function"})
				}
				if d.ID != "" {
					calls[p].ID = d.ID
				}
				if d.Function.Name != "" {
					calls[p].Function.Name = d.Function.Name
				}
				calls[p].Function.Arguments += d.Function.Arguments
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return sb.String(), calls, fmt.Errorf("ai: read stream: %w", err)
	}
	return sb.String(), calls, nil
}
