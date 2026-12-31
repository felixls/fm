package ai

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenAIExplainSSE(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"# Hi\"}}]}\n")
		fmt.Fprint(w, "\n: keep-alive\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\" there\"}}]}\n")
		fmt.Fprint(w, "data: [DONE]\n")
	}))
	defer srv.Close()

	c := NewOpenAIClient(Options{
		BaseURL: srv.URL + "/v1",
		APIKey:  "test-key",
		Model:   "test-model",
	})

	var chunks []string
	text, err := c.Explain(context.Background(), Request{Question: "q", Cwd: "/x"}, func(s string) {
		chunks = append(chunks, s)
	})
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	if text != "# Hi there" {
		t.Errorf("text = %q", text)
	}
	if strings.Join(chunks, "") != text {
		t.Errorf("chunks = %v, want concatenation %q", chunks, text)
	}
}

func TestOpenAIExplainHTTPError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom"))
	}))
	defer srv.Close()

	c := NewOpenAIClient(Options{BaseURL: srv.URL, APIKey: "k", Model: "m"})
	if _, err := c.Explain(context.Background(), Request{}, func(string) {}); err == nil {
		t.Fatal("expected error on 500")
	}
}

func TestOpenAIAPIKeyExplicit(t *testing.T) {
	t.Parallel()

	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n")
		fmt.Fprint(w, "data: [DONE]\n")
	}))
	defer srv.Close()

	// An explicitly configured key is used as-is and cached (sync.Once).
	c := NewOpenAIClient(Options{BaseURL: srv.URL, APIKey: "explicit", Model: "m"})
	if _, err := c.Explain(context.Background(), Request{}, func(string) {}); err != nil {
		t.Fatalf("Explain: %v", err)
	}
	if gotAuth != "Bearer explicit" {
		t.Errorf("Authorization = %q", gotAuth)
	}

	// Second call must reuse the resolved key (sync.Once).
	key, err := c.apiKey()
	if err != nil || key != "explicit" {
		t.Errorf("apiKey = %q, %v", key, err)
	}
}

func TestCommandClientExplain(t *testing.T) {
	t.Parallel()

	// The fake backend echoes the question back as markdown.
	c := NewCommandClient(`q=$(sed -n 's/.*"question":"\([^"]*\)".*/\1/p'); printf 'Q: %s\n' "$q"`)

	text, err := c.Explain(context.Background(), Request{Question: "what?"}, func(string) {})
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	if !strings.Contains(text, "what?") {
		t.Errorf("text = %q, want it to contain the question", text)
	}
}

func TestCommandClientStreamsLines(t *testing.T) {
	t.Parallel()

	c := NewCommandClient("printf 'a\\nb\\n'")
	var chunks []string
	text, err := c.Explain(context.Background(), Request{}, func(s string) {
		chunks = append(chunks, s)
	})
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	if text != "a\nb\n" {
		t.Errorf("text = %q", text)
	}
	if len(chunks) != 2 {
		t.Errorf("chunks = %v, want 2", chunks)
	}
}

func TestCommandClientError(t *testing.T) {
	t.Parallel()

	c := NewCommandClient("echo oops >&2; exit 3")
	if _, err := c.Explain(context.Background(), Request{}, func(string) {}); err == nil {
		t.Fatal("expected error on non-zero exit")
	} else if !strings.Contains(err.Error(), "oops") {
		t.Errorf("err = %v, want stderr tail", err)
	}
}
