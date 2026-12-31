package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Memento timeouts and caps: deterministic operations (search, get, and the
// add/update queueing) are quick, while /query runs an LLM round-trip on the
// server side. The result cap keeps one huge concept from blowing up the
// model's context.
const (
	mementoTimeout        = 60 * time.Second
	mementoQueryTimeout   = 120 * time.Second
	mementoSecretName     = "MEMENTO_API_KEY" //nolint:gosec // secret name, not a credential
	mementoMaxResultBytes = 12 * 1024
	mementoDefaultLimit   = 20
)

// Memento is a client for the Memento memory REST API:
// POST {baseURL}/api/v1/memory/{op} with Bearer auth. It backs the AI
// panel's memory tools; the feature activates when MEMENTO_URL is set.
type Memento struct {
	baseURL string
	apiKey  string

	http *http.Client

	keyOnce sync.Once
	key     string
}

// NewMemento creates a client for the given base URL. When apiKey is empty
// it is resolved lazily by running `secret MEMENTO_API_KEY`; with neither,
// the key stays empty so keyless servers work as-is.
func NewMemento(baseURL, apiKey string) *Memento {
	return &Memento{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		http:    &http.Client{},
	}
}

// resolveKey returns the bearer token, resolved lazily and cached for the
// process lifetime (same pattern as OpenAIClient.apiKey). A failing `secret`
// lookup is not fatal: the request simply goes keyless.
func (m *Memento) resolveKey() string {
	m.keyOnce.Do(func() {
		if m.apiKey != "" {
			m.key = m.apiKey
			return
		}
		out, err := exec.Command("secret", mementoSecretName).Output() //nolint:noctx // quick credential fetch
		if err != nil {
			return
		}
		m.key = strings.TrimSpace(string(out))
	})
	return m.key
}

// call posts one memory operation and returns the raw response body.
func (m *Memento) call(ctx context.Context, op string, args any, timeout time.Duration) (string, error) {
	body, err := json.Marshal(args)
	if err != nil {
		return "", fmt.Errorf("ai: encode %s args: %w", op, err)
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	url := m.baseURL + "/api/v1/memory/" + op
	httpReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("ai: build %s request: %w", op, err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if key := m.resolveKey(); key != "" {
		httpReq.Header.Set("Authorization", "Bearer "+key)
	}

	resp, err := m.http.Do(httpReq) //nolint:noctx // context travels in httpReq
	if err != nil {
		return "", fmt.Errorf("ai: memento %s: %w", op, err)
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20)) //nolint:mnd // generous envelope cap
	if err != nil {
		return "", fmt.Errorf("ai: memento %s: read response: %w", op, err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("ai: memento %s: %w: %s: %s", op, errHTTPStatus, resp.Status, errSnippet(data))
	}
	return strings.TrimSpace(string(data)), nil
}

// errSnippet extracts the server's {"error": ...} message (falling back to a
// clipped raw body) for error messages.
func errSnippet(data []byte) string {
	var env struct {
		Error string `json:"error"`
	}
	msg := strings.TrimSpace(string(data))
	if json.Unmarshal(data, &env) == nil && env.Error != "" {
		msg = env.Error
	}
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return msg
}

// Search runs the deterministic /search endpoint and returns the ranked hits
// as JSON. An empty query browses all concepts.
func (m *Memento) Search(ctx context.Context, query, typ, tag string, limit int) (string, error) {
	args := map[string]any{"query": query, "limit": mementoDefaultLimit}
	if limit > 0 {
		args["limit"] = limit
	}
	if typ != "" {
		args["type"] = typ
	}
	if tag != "" {
		args["tag"] = tag
	}
	return m.call(ctx, "search", args, mementoTimeout)
}

// Get reads one concept's full content by its bundle path.
func (m *Memento) Get(ctx context.Context, path string) (string, error) {
	data, err := m.call(ctx, "get", map[string]any{"path": path}, mementoTimeout)
	if err != nil {
		return "", err
	}
	var env struct {
		Content string `json:"content"`
	}
	if json.Unmarshal([]byte(data), &env) == nil && env.Content != "" {
		return env.Content, nil
	}
	return "(empty concept)", nil
}

// Query asks the KB for an LLM-synthesized answer over full concept content.
func (m *Memento) Query(ctx context.Context, question string) (string, error) {
	data, err := m.call(ctx, "query", map[string]any{"question": question}, mementoQueryTimeout)
	if err != nil {
		return "", err
	}
	var env struct {
		Answer string   `json:"answer"`
		Stored []string `json:"stored"`
	}
	_ = json.Unmarshal([]byte(data), &env)
	parts := []string{env.Answer}
	if len(env.Stored) > 0 {
		parts = append(parts, "Stored:\n"+strings.Join(env.Stored, "\n"))
	}
	return strings.Join(parts, "\n\n"), nil
}

// Add queues new knowledge; the server applies it asynchronously.
func (m *Memento) Add(ctx context.Context, content, suggestedPath string) (string, error) {
	args := map[string]any{"content": content}
	if suggestedPath != "" {
		args["suggested_path"] = suggestedPath
	}
	return m.mutation(ctx, "add", args)
}

// Update queues a correction of existing knowledge; the server applies it
// asynchronously.
func (m *Memento) Update(ctx context.Context, instruction string) (string, error) {
	return m.mutation(ctx, "update", map[string]any{"instruction": instruction})
}

// mutation posts an add/update and formats its envelope: queued mutations
// say so explicitly, since the change is not visible until the server's
// background worker processes the queue.
func (m *Memento) mutation(ctx context.Context, op string, args map[string]any) (string, error) {
	data, err := m.call(ctx, op, args, mementoTimeout)
	if err != nil {
		return "", err
	}
	var env struct {
		Queued       bool     `json:"queued"`
		QueueID      string   `json:"queue_id"`
		Pending      int      `json:"pending"`
		Summary      string   `json:"summary"`
		FilesChanged []string `json:"files_changed"`
	}
	_ = json.Unmarshal([]byte(data), &env)
	if env.Queued {
		pending := max(env.Pending, 1)
		return fmt.Sprintf("Queued. The memory will be stored by a background worker after the "+
			"queue idles (~10 minutes) — it is NOT visible yet (queue id: %s, %d pending). "+
			"Do not re-query or verify it.", env.QueueID, pending), nil
	}
	if len(env.FilesChanged) > 0 {
		return env.Summary + "\n\nChanged:\n" + strings.Join(env.FilesChanged, "\n"), nil
	}
	return env.Summary, nil
}

// ---------------------------------------------------------------------------
// LLM-callable tools (OpenAI function-calling schema + dispatch)
// ---------------------------------------------------------------------------

// toolSpec is one OpenAI function-calling tool definition.
type toolSpec struct {
	Type     string       `json:"type"`
	Function toolSpecFunc `json:"function"`
}

type toolSpecFunc struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// mementoTools returns the tool definitions sent with every chat request
// when the Memento KB is configured.
func mementoTools() []toolSpec {
	str := func(desc string) map[string]any {
		return map[string]any{"type": "string", "description": desc}
	}
	obj := func(props map[string]any, required ...string) map[string]any {
		s := map[string]any{"type": "object", "properties": props}
		if len(required) > 0 {
			s["required"] = required
		}
		return s
	}
	return []toolSpec{
		{Type: "function", Function: toolSpecFunc{
			Name:        "memory_query",
			Description: "Ask the Memento knowledge base a question and get an LLM-synthesized answer that reads full concept content. The default tool for retrieving, reading or summarizing stored knowledge. For raw hits use memory_search.",
			Parameters:  obj(map[string]any{"question": str("The question to answer from stored knowledge.")}, "question"),
		}},
		{Type: "function", Function: toolSpecFunc{
			Name:        "memory_search",
			Description: "Fast deterministic search over the Memento KB (no LLM). Returns ranked concept hits (title/path/snippet) as JSON, not full content. Use it for cheap discovery or locating concept paths; pass a hit's path to memory_get. Empty query = browse all concepts.",
			Parameters: obj(map[string]any{
				"query": str("Keyword query string. Leave empty for browse mode (lists all concepts)."),
				"type":  str("Filter by concept type (case-insensitive)."),
				"tag":   str("Comma-separated tag filter, e.g. 'config,go'."),
				"limit": map[string]any{"type": "number", "description": "Maximum hits to return (default 20)."},
			}),
		}},
		{Type: "function", Function: toolSpecFunc{
			Name:        "memory_get",
			Description: "Read the full content of one Memento concept by its bundle path — the 'path' value in memory_search hits (e.g. '/profiles/<username>.md'). Deterministic, no LLM: use memory_search to find a path first.",
			Parameters:  obj(map[string]any{"path": str("Bundle-relative concept path, e.g. '/profiles/<username>.md'.")}, "path"),
		}},
		{Type: "function", Function: toolSpecFunc{
			Name:        "memory_add",
			Description: "Persist new knowledge to the Memento KB — a fact, decision, preference or documentation. Stored asynchronously: queued and applied by a background worker after the queue idles (~10 minutes); the change is not visible immediately, so do not re-query or verify right after adding.",
			Parameters: obj(map[string]any{
				"content":        str("The knowledge to persist — a fact, decision, preference or documentation."),
				"suggested_path": str("Optional suggested bundle-relative path, e.g. '/decisions/deploy-on-fridays.md'."),
			}, "content"),
		}},
		{Type: "function", Function: toolSpecFunc{
			Name:        "memory_update",
			Description: "Update existing knowledge in the Memento KB when facts change or need correction. Stored asynchronously: queued and applied by a background worker after the queue idles (~10 minutes); the change is not visible immediately.",
			Parameters:  obj(map[string]any{"instruction": str("What to update and how.")}, "instruction"),
		}},
	}
}

// errUnknownTool marks a tool name the client does not implement.
var errUnknownTool = errors.New("unknown memory tool")

// Dispatch runs a memory tool by name with its JSON arguments and returns
// the tool result text. Errors are returned for the caller to hand back to
// the model as tool output — a failing tool never aborts the explanation.
func (m *Memento) Dispatch(ctx context.Context, name, argsJSON string) (string, error) {
	var result string
	var err error
	switch name {
	case "memory_query":
		result, err = m.dispatchQuery(ctx, argsJSON)
	case "memory_search":
		result, err = m.dispatchSearch(ctx, argsJSON)
	case "memory_get":
		result, err = m.dispatchGet(ctx, argsJSON)
	case "memory_add":
		result, err = m.dispatchAdd(ctx, argsJSON)
	case "memory_update":
		result, err = m.dispatchUpdate(ctx, argsJSON)
	default:
		return "", fmt.Errorf("ai: %w %q", errUnknownTool, name)
	}
	if err != nil {
		return "", err
	}
	return truncateText(result, mementoMaxResultBytes), nil
}

func (m *Memento) dispatchQuery(ctx context.Context, argsJSON string) (string, error) {
	var a struct {
		Question string `json:"question"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &a); err != nil {
		return "", fmt.Errorf("ai: memory_query args: %w", err)
	}
	return m.Query(ctx, a.Question)
}

func (m *Memento) dispatchSearch(ctx context.Context, argsJSON string) (string, error) {
	var a struct {
		Query string `json:"query"`
		Type  string `json:"type"`
		Tag   string `json:"tag"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &a); err != nil {
		return "", fmt.Errorf("ai: memory_search args: %w", err)
	}
	return m.Search(ctx, a.Query, a.Type, a.Tag, a.Limit)
}

func (m *Memento) dispatchGet(ctx context.Context, argsJSON string) (string, error) {
	var a struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &a); err != nil {
		return "", fmt.Errorf("ai: memory_get args: %w", err)
	}
	return m.Get(ctx, a.Path)
}

func (m *Memento) dispatchAdd(ctx context.Context, argsJSON string) (string, error) {
	var a struct {
		Content       string `json:"content"`
		SuggestedPath string `json:"suggested_path"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &a); err != nil {
		return "", fmt.Errorf("ai: memory_add args: %w", err)
	}
	return m.Add(ctx, a.Content, a.SuggestedPath)
}

func (m *Memento) dispatchUpdate(ctx context.Context, argsJSON string) (string, error) {
	var a struct {
		Instruction string `json:"instruction"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &a); err != nil {
		return "", fmt.Errorf("ai: memory_update args: %w", err)
	}
	return m.Update(ctx, a.Instruction)
}

// truncateText caps a tool result so one huge concept cannot blow up the
// model's context.
func truncateText(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes] + "\n\n... (truncated — query more specifically to explore further)"
}

// MementoNote returns a one-line note about the Memento KB for the command
// backend wrappers (which have no tool loop of their own — a pi-based
// wrapper gets the memory tools natively via its extensions). Empty when
// MEMENTO_URL is unset.
func MementoNote() string {
	url := strings.TrimSpace(os.Getenv("MEMENTO_URL"))
	if url == "" {
		return ""
	}
	return "A Memento knowledge base is available at " + url +
		": when memory tools are exposed (memory_query, memory_search, memory_get, " +
		"memory_add, memory_update), prefer memory_query for stored content and " +
		"memory_search to locate concepts; use them whenever the provided context " +
		"is not enough, and queue lasting facts or decisions with memory_add."
}
