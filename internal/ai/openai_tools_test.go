package ai

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// toolCallRound emits one SSE response whose only delta is a tool call,
// split across fragments (id+name in one, arguments in another) — the way
// OpenAI-compatible servers stream them.
func toolCallRound(w http.ResponseWriter, id, name, args string) {
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":%q,\"function\":{\"name\":%q,\"arguments\":\"\"}}]}}]}\n",
		id, name)
	fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":%q}}]}}]}\n",
		args)
	fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n")
	fmt.Fprint(w, "data: [DONE]\n")
}

func TestOpenAIToolCallLoop(t *testing.T) {
	t.Parallel()

	// Memento server: answers one search.
	mem := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/search") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		fmt.Fprint(w, `[{"path":"/projects/fm.md","title":"fm","score":3}]`)
	}))
	defer mem.Close()

	var chatBodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		chatBodies = append(chatBodies, string(body))
		w.Header().Set("Content-Type", "text/event-stream")
		if len(chatBodies) == 1 {
			toolCallRound(w, "call_1", "memory_search", `{"query":"fm"}`)
			return
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"done\"}}]}\n")
		fmt.Fprint(w, "data: [DONE]\n")
	}))
	defer srv.Close()

	c := NewOpenAIClient(Options{
		BaseURL: srv.URL,
		Model:   "m",
		Memento: NewMemento(mem.URL, "k"),
	})

	var chunks []string
	text, err := c.Explain(context.Background(), Request{Question: "q"}, func(s string) {
		chunks = append(chunks, s)
	})
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	if text != "done" {
		t.Errorf("text = %q, want %q", text, "done")
	}
	joined := strings.Join(chunks, "")
	if !strings.Contains(joined, "memory_search") {
		t.Error("tool status line missing from streamed chunks")
	}
	if strings.Contains(text, "🧠") {
		t.Error("status line leaked into the returned text")
	}
	if len(chatBodies) != 2 {
		t.Fatalf("chat requests = %d, want 2", len(chatBodies))
	}
	// The second request must carry the tool schemas and the tool result.
	if !strings.Contains(chatBodies[1], "\"tools\"") {
		t.Error("second request missing tool schemas")
	}
	if !strings.Contains(chatBodies[1], "/projects/fm.md") {
		t.Error("second request missing the tool result")
	}
	if !strings.Contains(chatBodies[1], "call_1") {
		t.Error("second request missing the tool_call id linkage")
	}
	// The system prompt must mention the knowledge base.
	if !strings.Contains(chatBodies[1], "Memento knowledge base") {
		t.Error("system prompt missing the memento section")
	}
}

func TestOpenAIToolRoundCap(t *testing.T) {
	t.Parallel()

	mem := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `[]`)
	}))
	defer mem.Close()

	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		toolCallRound(w, "call_x", "memory_search", `{"query":"loop"}`)
	}))
	defer srv.Close()

	c := NewOpenAIClient(Options{
		BaseURL: srv.URL,
		Model:   "m",
		Memento: NewMemento(mem.URL, "k"),
	})
	if _, err := c.Explain(context.Background(), Request{}, func(string) {}); err != nil {
		t.Fatalf("Explain: %v", err)
	}
	// maxToolRounds tool rounds, then one final tool-less request whose
	// (ignored) tool calls end the loop.
	if requests != maxToolRounds+1 {
		t.Errorf("requests = %d, want %d", requests, maxToolRounds+1)
	}
}

func TestOpenAIToolErrorReachesModel(t *testing.T) {
	t.Parallel()

	// Memento server down → the dispatch error is returned as tool output.
	mem := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer mem.Close()

	var chatBodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		chatBodies = append(chatBodies, string(body))
		if len(chatBodies) == 1 {
			toolCallRound(w, "c1", "memory_search", `{"query":"x"}`)
			return
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n")
		fmt.Fprint(w, "data: [DONE]\n")
	}))
	defer srv.Close()

	c := NewOpenAIClient(Options{BaseURL: srv.URL, Model: "m", Memento: NewMemento(mem.URL, "k")})
	text, err := c.Explain(context.Background(), Request{}, func(string) {})
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	if text != "ok" {
		t.Errorf("text = %q", text)
	}
	if len(chatBodies) != 2 {
		t.Fatalf("chat requests = %d, want 2", len(chatBodies))
	}
	// The dispatch error must be handed back as tool output, not abort.
	if !strings.Contains(chatBodies[1], "memory_search failed") {
		t.Errorf("second request = %s, want the tool error as output", chatBodies[1])
	}
}

func TestOpenAIToolContentAccumulates(t *testing.T) {
	t.Parallel()

	// The model answers AND queues memory_add in the same turn: the answer
	// streamed before the tool call must survive the tool round instead of
	// being replaced by the (often empty) follow-up.
	mem := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/add") {
			fmt.Fprint(w, `{"queued":true,"queue_id":"q9"}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mem.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		// Round 2 carries the tool result ("role":"tool"); the tool schemas
		// mention memory_add in every request, so they cannot discriminate.
		if strings.Contains(string(body), `"role":"tool"`) {
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"stored.\"}}]}\n")
			fmt.Fprint(w, "data: [DONE]\n")
			return
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"the answer\"}}]}\n")
		toolCallRound(w, "c1", "memory_add", `{"content":"x"}`)
	}))
	defer srv.Close()

	c := NewOpenAIClient(Options{BaseURL: srv.URL, Model: "m", Memento: NewMemento(mem.URL, "k")})
	text, err := c.Explain(context.Background(), Request{}, func(string) {})
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	if text != "the answer\n\nstored." {
		t.Errorf("text = %q, want both rounds' content", text)
	}
}
