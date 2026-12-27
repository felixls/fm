package ai

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestBuildMessagesPromptBudget(t *testing.T) {
	t.Parallel()

	// Every background section is huge: the budget must drop the
	// lowest-priority ones (related files, then project) and keep the
	// subject, the question and the directory context.
	fill := func(c byte) string {
		return strings.Repeat(string([]byte{c}), 100*1024)
	}
	req := Request{
		Question:   "what does it do?",
		Path:       "/repo/main.go",
		Content:    fill('C'),
		DirContext: fill('D'),
		Project:    fill('P'),
		Related:    fill('R'),
		Cwd:        "/repo",
	}
	msgs := buildMessages(req)
	user := msgs[len(msgs)-1].Content
	if len(user) > MaxPromptBytes {
		t.Errorf("user message = %d bytes, budget is %d", len(user), MaxPromptBytes)
	}
	for _, want := range []string{"## Subject", "## Question", "D"} {
		if !strings.Contains(user, want) {
			t.Errorf("user message lost high-priority section %q", want)
		}
	}
	for _, dropped := range []string{"R", "P"} {
		if strings.Contains(user, dropped) {
			t.Errorf("low-priority section %q should have been dropped", dropped)
		}
	}
}

func TestBuildMessages(t *testing.T) {
	t.Parallel()

	req := Request{
		Question:   "what does Load do?",
		History:    []Turn{{Question: "first?", Answer: "first answer"}},
		Path:       "/repo/main.go",
		Content:    "package main",
		DirContext: "## Directory listing\n- main.go",
		Cwd:        "/repo",
	}

	msgs := buildMessages(req)
	if len(msgs) != 4 { // system + history pair + user
		t.Fatalf("got %d messages, want 4", len(msgs))
	}
	if msgs[0].Role != "system" {
		t.Errorf("first message role = %q, want system", msgs[0].Role)
	}
	if msgs[1].Role != "user" || msgs[1].Content != "first?" {
		t.Errorf("history user message = %+v", msgs[1])
	}
	if msgs[2].Role != "assistant" || msgs[2].Content != "first answer" {
		t.Errorf("history assistant message = %+v", msgs[2])
	}

	user := msgs[3].Content
	if s, d := strings.Index(user, "## Subject"), strings.Index(user, "## Directory listing"); s < 0 || d < 0 || s > d {
		t.Errorf("subject section should precede directory context: %q", user)
	}

	// Partial answers (batched sessions) belong right after the subject.
	req.Partials = "## Partial answer — batch 1/2 (b.go)\nbatch one\n"
	msgs = buildMessages(req)
	user = msgs[len(msgs)-1].Content
	if i, p := strings.Index(user, "## Subject"), strings.Index(user, "## Partial answer"); p < 0 || i > p {
		t.Errorf("subject section should precede partial answers: %q", user)
	}
	if !strings.Contains(user, "batch one") {
		t.Error("user message missing partial answers")
	}
	for _, want := range []string{"/repo", "## Directory listing", "/repo/main.go", "package main", "what does Load do?"} {
		if !strings.Contains(user, want) {
			t.Errorf("user message missing %q", want)
		}
	}
}

func TestTrimHistory(t *testing.T) {
	t.Parallel()

	history := make([]Turn, 0, 30)
	for i := range 30 {
		history = append(history, Turn{
			Question: fmt.Sprintf("q%d", i),
			Answer:   strings.Repeat("a", 1024),
		})
	}
	trimmed := TrimHistory(history)
	if len(trimmed) != MaxHistoryTurns {
		t.Fatalf("len(trimmed) = %d, want %d", len(trimmed), MaxHistoryTurns)
	}
	if trimmed[len(trimmed)-1].Question != "q29" {
		t.Error("trimming should keep the newest turns")
	}

	// The byte budget trims further even under the turn cap.
	big := make([]Turn, 0, MaxHistoryTurns)
	for range MaxHistoryTurns {
		big = append(big, Turn{Question: "q", Answer: strings.Repeat("a", MaxHistoryBytes/4)})
	}
	got := TrimHistory(big)
	if len(got) >= len(big) {
		t.Errorf("byte budget should trim, kept %d of %d", len(got), len(big))
	}
	if got[len(got)-1].Answer != big[len(big)-1].Answer {
		t.Error("byte-budget trimming should keep the newest turn")
	}
}

func TestFromEnvCommandOverride(t *testing.T) {
	t.Setenv("FM_AI_CMD", "my-llm-wrapper")
	t.Setenv("FM_AI_URL", "http://example:1/v1")

	c, err := FromEnv()
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	cmd, ok := c.(*CommandClient)
	if !ok {
		t.Fatalf("FromEnv returned %T, want *CommandClient", c)
	}
	if cmd.cmdLine != "my-llm-wrapper" {
		t.Errorf("cmdLine = %q", cmd.cmdLine)
	}
}

func TestFromEnvOpenAIDefaults(t *testing.T) {
	t.Setenv("FM_AI_CMD", "")
	t.Setenv("FM_AI_URL", "")
	t.Setenv("FM_AI_API_KEY", "")
	t.Setenv("FM_AI_MODEL", "")
	t.Setenv("FM_AI_TIMEOUT", "")

	c, err := FromEnv()
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	oai, ok := c.(*OpenAIClient)
	if !ok {
		t.Fatalf("FromEnv returned %T, want *OpenAIClient", c)
	}
	if oai.opts.BaseURL != defaultURL {
		t.Errorf("BaseURL = %q, want %q", oai.opts.BaseURL, defaultURL)
	}
	if oai.opts.Model != defaultModel {
		t.Errorf("Model = %q, want %q", oai.opts.Model, defaultModel)
	}
	if oai.opts.Timeout != defaultTimeout {
		t.Errorf("Timeout = %v, want %v", oai.opts.Timeout, defaultTimeout)
	}
}

func TestFromEnvInvalidTimeout(t *testing.T) {
	t.Setenv("FM_AI_CMD", "")
	t.Setenv("FM_AI_TIMEOUT", "nope")

	if _, err := FromEnv(); err == nil {
		t.Fatal("expected error for invalid FM_AI_TIMEOUT")
	}
}

// compile-time check that clients satisfy the interface.
var (
	_ Client = (*OpenAIClient)(nil)
	_ Client = (*CommandClient)(nil)
	_        = context.Background
)
