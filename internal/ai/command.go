package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
)

// CommandClient runs an external command that receives the Request as JSON
// on stdin and returns markdown on stdout. It is the generalization hook for
// environments without a direct LLM endpoint (e.g. a wrapper around any
// CLI).
type CommandClient struct {
	cmdLine string
}

// NewCommandClient creates a client that runs cmdLine via `sh -c`.
func NewCommandClient(cmdLine string) *CommandClient {
	return &CommandClient{cmdLine: cmdLine}
}

// ID implements Client.
func (c *CommandClient) ID() string {
	return "cmd:" + c.cmdLine
}

// Explain implements Client: the JSON request goes to the command's stdin,
// markdown is streamed from stdout through onChunk.
func (c *CommandClient) Explain(ctx context.Context, req Request, onChunk func(string)) (string, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return "", fmt.Errorf("ai: encode request: %w", err)
	}

	cmd := exec.CommandContext(ctx, "sh", "-c", c.cmdLine) //nolint:gosec // command line comes from $FM_AI_CMD
	cmd.Stdin = bytes.NewReader(payload)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", fmt.Errorf("ai: stdout pipe: %w", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("ai: start %q: %w", c.cmdLine, err)
	}

	var sb strings.Builder
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024) //nolint:mnd // allow long lines
	for scanner.Scan() {
		line := scanner.Text() + "\n"
		sb.WriteString(line)
		onChunk(line)
	}
	if err := scanner.Err(); err != nil {
		return sb.String(), fmt.Errorf("ai: read output: %w", err)
	}

	if err := cmd.Wait(); err != nil {
		return sb.String(), fmt.Errorf("ai: %q: %w (%s)", c.cmdLine, err, tailLine(stderr.String()))
	}
	return sb.String(), nil
}

// tailLine collapses s to its last non-empty line for error messages.
func tailLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if lines[i] != "" {
			return lines[i]
		}
	}
	return "no output"
}
