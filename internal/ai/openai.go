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

// ID implements Client.
func (c *OpenAIClient) ID() string {
	return "openai:" + c.opts.BaseURL + ":" + c.opts.Model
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

// Explain implements Client by streaming /chat/completions SSE deltas.
func (c *OpenAIClient) Explain(ctx context.Context, req Request, onChunk func(string)) (string, error) {
	key, err := c.apiKey()
	if err != nil {
		return "", err
	}

	body, err := json.Marshal(map[string]any{
		"model":    c.opts.Model,
		"messages": buildMessages(req),
		"stream":   true,
	})
	if err != nil {
		return "", fmt.Errorf("ai: encode request: %w", err)
	}

	url := strings.TrimRight(c.opts.BaseURL, "/") + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("ai: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if key != "" {
		httpReq.Header.Set("Authorization", "Bearer "+key)
	}

	resp, err := c.http.Do(httpReq) //nolint:noctx // context travels in httpReq
	if err != nil {
		return "", fmt.Errorf("ai: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("ai: %w: %s: %s", errHTTPStatus, resp.Status, strings.TrimSpace(string(data)))
	}

	return c.readSSE(resp.Body, onChunk)
}

// sseChunk is the subset of a chat-completions delta we care about.
type sseChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
	} `json:"choices"`
}

// readSSE consumes an SSE stream, emitting delta contents through onChunk
// until the [DONE] sentinel or EOF, and returns the concatenated text.
func (c *OpenAIClient) readSSE(r io.Reader, onChunk func(string)) (string, error) {
	var sb strings.Builder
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
			if ch.Delta.Content == "" {
				continue
			}
			sb.WriteString(ch.Delta.Content)
			onChunk(ch.Delta.Content)
		}
	}
	if err := scanner.Err(); err != nil {
		return sb.String(), fmt.Errorf("ai: read stream: %w", err)
	}
	return sb.String(), nil
}
