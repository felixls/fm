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

func TestMementoOps(t *testing.T) {
	t.Parallel()

	var gotAuth, gotPath string
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/search"):
			fmt.Fprint(w, `[{"path":"/projects/fm.md","title":"fm","score":3}]`)
		case strings.HasSuffix(r.URL.Path, "/get"):
			fmt.Fprint(w, `{"path":"/projects/fm.md","content":"# fm\nstuff"}`)
		case strings.HasSuffix(r.URL.Path, "/query"):
			fmt.Fprint(w, `{"answer":"fm is a file manager","stored":["/projects/fm.md"]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	m := NewMemento(srv.URL, "k")
	ctx := context.Background()

	got, err := m.Search(ctx, "fm", "", "", 0)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if !strings.Contains(got, "/projects/fm.md") {
		t.Errorf("Search = %q, want the hit", got)
	}
	if gotAuth != "Bearer k" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if gotPath != "/api/v1/memory/search" {
		t.Errorf("path = %q", gotPath)
	}
	if !strings.Contains(bodies[0], `"limit":20`) {
		t.Errorf("search args = %s, want the default limit", bodies[0])
	}

	got, err = m.Get(ctx, "/projects/fm.md")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got != "# fm\nstuff" {
		t.Errorf("Get = %q", got)
	}

	got, err = m.Query(ctx, "what is fm?")
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if !strings.Contains(got, "fm is a file manager") || !strings.Contains(got, "Stored:") {
		t.Errorf("Query = %q, want answer + stored paths", got)
	}
}

func TestMementoGetEmpty(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"path":"/nope.md","content":""}`)
	}))
	defer srv.Close()

	got, err := NewMemento(srv.URL, "").Get(context.Background(), "/nope.md")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got != "(empty concept)" {
		t.Errorf("Get = %q", got)
	}
}

func TestMementoAddUpdateQueued(t *testing.T) {
	t.Parallel()

	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
		fmt.Fprint(w, `{"queued":true,"queue_id":"q1","pending":2}`)
	}))
	defer srv.Close()

	m := NewMemento(srv.URL, "k")
	ctx := context.Background()

	got, err := m.Add(ctx, "fm uses memento tools", "/decisions/fm-memento.md")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if !strings.Contains(got, "Queued") || !strings.Contains(got, "q1") || !strings.Contains(got, "NOT visible") {
		t.Errorf("Add = %q, want the queued envelope", got)
	}
	if !strings.Contains(bodies[0], "suggested_path") {
		t.Errorf("add args = %s, want suggested_path forwarded", bodies[0])
	}

	got, err = m.Update(ctx, "the port changed")
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if !strings.Contains(got, "Queued") {
		t.Errorf("Update = %q", got)
	}
}

func TestMementoError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"boom"}`))
	}))
	defer srv.Close()

	_, err := NewMemento(srv.URL, "k").Search(context.Background(), "q", "", "", 0)
	if err == nil {
		t.Fatal("expected error on 500")
	}
	if !strings.Contains(err.Error(), "boom") {
		t.Errorf("err = %v, want the server error message", err)
	}
}

func TestMementoDispatch(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/get"):
			fmt.Fprint(w, `{"path":"/x.md","content":"`+strings.Repeat("z", mementoMaxResultBytes+100)+`"}`)
		case strings.HasSuffix(r.URL.Path, "/search"):
			fmt.Fprint(w, `[]`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	m := NewMemento(srv.URL, "k")
	ctx := context.Background()

	// Truncation caps oversized tool results.
	got, err := m.Dispatch(ctx, "memory_get", `{"path":"/x.md"}`)
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if len(got) > mementoMaxResultBytes+128 || !strings.Contains(got, "truncated") {
		t.Errorf("Dispatch result len = %d, want truncation", len(got))
	}

	if _, err := m.Dispatch(ctx, "memory_search", `{"query":"fm"}`); err != nil {
		t.Fatalf("Dispatch search: %v", err)
	}

	if _, err := m.Dispatch(ctx, "memory_bogus", `{}`); err == nil {
		t.Error("expected error for unknown tool")
	}
	if _, err := m.Dispatch(ctx, "memory_get", `not json`); err == nil {
		t.Error("expected error for invalid args")
	}
}

func TestMementoNote(t *testing.T) {
	t.Setenv("MEMENTO_URL", "")
	if got := MementoNote(); got != "" {
		t.Errorf("MementoNote = %q, want empty when MEMENTO_URL is unset", got)
	}
	t.Setenv("MEMENTO_URL", "http://memento:3800")
	if got := MementoNote(); !strings.Contains(got, "http://memento:3800") {
		t.Errorf("MementoNote = %q, want the URL mentioned", got)
	}
}

func TestFromEnvMemento(t *testing.T) {
	t.Setenv("FM_AI_CMD", "")
	t.Setenv("MEMENTO_URL", "http://memento:3800")
	t.Setenv("MEMENTO_API_KEY", "mk")

	c, err := FromEnv()
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	oai, ok := c.(*OpenAIClient)
	if !ok {
		t.Fatalf("FromEnv returned %T, want *OpenAIClient", c)
	}
	if oai.opts.Memento == nil {
		t.Fatal("MEMENTO_URL set but no memento client")
	}
	if oai.opts.Memento.baseURL != "http://memento:3800" {
		t.Errorf("baseURL = %q", oai.opts.Memento.baseURL)
	}
	// The cache ID must not mix tool-enabled and tool-less runs.
	if !strings.HasSuffix(oai.ID(), "+memento") {
		t.Errorf("ID = %q, want +memento suffix", oai.ID())
	}
}

func TestFromEnvMementoOff(t *testing.T) {
	t.Setenv("FM_AI_CMD", "")
	t.Setenv("MEMENTO_URL", "")

	c, err := FromEnv()
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	oai := c.(*OpenAIClient)
	if oai.opts.Memento != nil {
		t.Error("MEMENTO_URL unset but memento client configured")
	}
	if strings.Contains(oai.ID(), "memento") {
		t.Errorf("ID = %q, want no memento suffix", oai.ID())
	}
}
