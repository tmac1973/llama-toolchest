package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// --- OpenAI-compatible types ---

type message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type toolCall struct {
	Index    int          `json:"index"`
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function functionCall `json:"function"`
}

type functionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type tool struct {
	Type     string       `json:"type"`
	Function toolFunction `json:"function"`
}

type toolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

type request struct {
	Model    string    `json:"model,omitempty"`
	Messages []message `json:"messages"`
	Tools    []tool    `json:"tools,omitempty"`
	Stream   bool      `json:"stream"`
}

type delta struct {
	Content          string     `json:"content"`
	ReasoningContent string     `json:"reasoning_content"`
	ToolCalls        []toolCall `json:"tool_calls,omitempty"`
}

type choice struct {
	Delta        delta  `json:"delta"`
	FinishReason string `json:"finish_reason"`
}

type streamEvent struct {
	Choices []choice `json:"choices"`
}

// --- Tool definitions ---

var tools = []tool{
	{
		Type: "function",
		Function: toolFunction{
			Name:        "list_directory",
			Description: "List files and directories at the given path",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","description":"Directory path to list (relative to working directory)"}},"required":["path"]}`),
		},
	},
	{
		Type: "function",
		Function: toolFunction{
			Name:        "read_file",
			Description: "Read the contents of a file",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","description":"File path to read (relative to working directory)"}},"required":["path"]}`),
		},
	},
	{
		Type: "function",
		Function: toolFunction{
			Name:        "run_command",
			Description: "Run a shell command and return its output. Use for things like grep, wc, find, etc.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"command":{"type":"string","description":"Shell command to execute"}},"required":["command"]}`),
		},
	},
}

// maxToolResult is the largest tool result (in bytes) sent back to the model.
const maxToolResult = 8192

// resolveToolPath returns the full path for a path given to a file tool.
// A relative path is taken relative to workDir. An absolute path is used
// as given. The result must be workDir itself or a path inside it; any
// other path (for example "../x" or "/etc/passwd") returns an error.
// Symbolic links are not followed.
func resolveToolPath(workDir, p string) (string, error) {
	base, err := filepath.Abs(workDir)
	if err != nil {
		return "", err
	}
	full := p
	if !filepath.IsAbs(full) {
		full = filepath.Join(base, full)
	}
	full = filepath.Clean(full)
	rel, err := filepath.Rel(base, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q is outside the working directory %s", p, base)
	}
	return full, nil
}

// truncateResult cuts s to maxToolResult bytes and adds a note when it
// was cut.
func truncateResult(s string) string {
	if len(s) <= maxToolResult {
		return s
	}
	return s[:runeBoundary(s, maxToolResult)] + "\n... (truncated)"
}

// runeBoundary returns the largest index i <= n where s can be cut
// without splitting a UTF-8 character. It expects n < len(s).
func runeBoundary(s string, n int) int {
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return n
}

func executeTool(name, argsJSON, workDir string) string {
	var args map[string]string
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return fmt.Sprintf("error parsing arguments: %v", err)
	}

	switch name {
	case "list_directory":
		path := args["path"]
		if path == "" {
			path = "."
		}
		fullPath, err := resolveToolPath(workDir, path)
		if err != nil {
			return fmt.Sprintf("error: %v", err)
		}
		entries, err := os.ReadDir(fullPath)
		if err != nil {
			return fmt.Sprintf("error: %v", err)
		}
		var lines []string
		for _, e := range entries {
			suffix := ""
			if e.IsDir() {
				suffix = "/"
			}
			lines = append(lines, e.Name()+suffix)
		}
		return strings.Join(lines, "\n")

	case "read_file":
		path := args["path"]
		fullPath, err := resolveToolPath(workDir, path)
		if err != nil {
			return fmt.Sprintf("error: %v", err)
		}
		data, err := os.ReadFile(fullPath)
		if err != nil {
			return fmt.Sprintf("error: %v", err)
		}
		// Truncate very large files
		return truncateResult(string(data))

	case "run_command":
		command := args["command"]
		cmd := exec.Command("bash", "-c", command)
		cmd.Dir = workDir
		out, err := cmd.CombinedOutput()
		result := string(out)
		if err != nil {
			result += fmt.Sprintf("\nexit status: %v", err)
		}
		return truncateResult(result)

	default:
		return fmt.Sprintf("unknown tool: %s", name)
	}
}

// --- Main ---

func usage() {
	fmt.Fprintf(os.Stderr, `Usage: agent [flags]

A simple agentic chat client that connects to an OpenAI-compatible API
endpoint and can use tools to explore the local filesystem.

Connection flags (pick one style):
  -host HOST        Server hostname or IP (default: localhost)
  -port PORT        Server port (default: 3000)
  -url  URL         Full endpoint URL — overrides -host/-port
                    (default: http://localhost:3000/v1/chat/completions)

Request flags:
  -model MODEL      Model name to send in requests (optional)
  -api-key KEY      API key for Authorization header. Prefer setting
                    LLAMA_API_KEY: a flag value shows in ps and shell history
  -system PROMPT    Override the default system prompt

Tool flags:
  -no-tools         Disable tool use (plain chat mode)
  -work-dir DIR     Working directory for tool execution (default: cwd)

Examples:
  agent                                     # connect to localhost:3000
  agent -host 192.168.1.50                  # remote server, default port
  agent -host gpu-box -port 8080            # remote server, custom port
  agent -url https://my-server/v1/chat/completions  # full URL
                                            # (port 443 uses https://)
  agent -model qwen3-32b -no-tools          # plain chat with specific model
  LLAMA_API_KEY=sk-xxx agent -host api.example.com -port 443
`)
	os.Exit(0)
}

// endpointURL builds the chat completions URL from -host and -port.
// Port 443 is HTTPS; every other port is plain HTTP.
func endpointURL(host string, port int) string {
	if port == 443 {
		return fmt.Sprintf("https://%s/v1/chat/completions", host)
	}
	return fmt.Sprintf("http://%s:%d/v1/chat/completions", host, port)
}

// keyInClear reports whether a request to rawURL would send the API key
// unencrypted to another machine: plain HTTP to a host that is not this
// one.
func keyInClear(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "http" {
		return false
	}
	h := u.Hostname()
	if h == "localhost" {
		return false
	}
	ip := net.ParseIP(h)
	return ip == nil || !ip.IsLoopback()
}

func main() {
	host := flag.String("host", "localhost", "server hostname or IP")
	port := flag.Int("port", 3000, "server port")
	urlFlag := flag.String("url", "", "full API endpoint URL (overrides -host/-port)")
	model := flag.String("model", "", "model name (optional)")
	apiKey := flag.String("api-key", "", "API key; prefer the LLAMA_API_KEY env var, because a flag value shows in ps and shell history")
	system := flag.String("system", "", "system prompt")
	noTools := flag.Bool("no-tools", false, "disable tool use")
	workDirFlag := flag.String("work-dir", "", "working directory for tools (default: cwd)")
	showHelp := flag.Bool("help", false, "show help")
	flag.BoolVar(showHelp, "h", false, "show help")
	flag.Usage = func() { usage() }
	flag.Parse()

	if *showHelp {
		usage()
	}

	// Build the endpoint URL
	apiURL := *urlFlag
	if apiURL == "" {
		apiURL = endpointURL(*host, *port)
	}

	// Resolve API key: flag > env. The flag is kept for old scripts;
	// LLAMA_API_KEY is the preferred way.
	authKey := *apiKey
	if authKey == "" {
		authKey = os.Getenv("LLAMA_API_KEY")
	}

	if authKey != "" && keyInClear(apiURL) {
		fmt.Fprintf(os.Stderr, "Warning: the API key goes to %s over plain HTTP. Anyone on the network path can read it. Use an https:// -url.\n", apiURL)
	}

	workDir := *workDirFlag
	if workDir == "" {
		workDir, _ = os.Getwd()
	}

	fmt.Fprintf(os.Stderr, "Connecting to %s\n", apiURL)

	var history []message

	defaultSystem := fmt.Sprintf("You are a helpful assistant. You have access to tools that let you explore the filesystem. The current working directory is: %s", workDir)
	if *system != "" {
		defaultSystem = *system
	}
	history = append(history, message{Role: "system", Content: defaultSystem})

	var activeTools []tool
	if !*noTools {
		activeTools = tools
	}

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 1024*1024), 1024*1024)

	for {
		fmt.Print("\n> ")
		if !scanner.Scan() {
			break
		}
		input := strings.TrimSpace(scanner.Text())
		if input == "" {
			continue
		}
		if input == "/quit" || input == "/exit" {
			break
		}
		if input == "/clear" {
			history = history[:1] // keep system prompt
			fmt.Println("(conversation cleared)")
			continue
		}

		history = append(history, message{Role: "user", Content: input})

		// Loop to handle tool calls (max 10 rounds to prevent infinite loops)
		for round := 0; round < 10; round++ {
			reply, pendingCalls, err := chat(apiURL, *model, authKey, history, activeTools)
			if err != nil {
				fmt.Fprintf(os.Stderr, "\nerror: %v\n", err)
				// Only remove the user message on the first round
				if round == 0 {
					history = history[:len(history)-1]
				}
				break
			}

			// Some models (Qwen3) emit tool calls as <tool_call> tags in content
			if len(pendingCalls) == 0 && strings.Contains(reply, "<tool_call>") {
				pendingCalls = parseContentToolCalls(reply)
			}

			// Filter out tool calls with empty/missing function names or arguments
			var validCalls []toolCall
			for _, tc := range pendingCalls {
				if tc.Function.Name == "" {
					continue
				}
				if !json.Valid([]byte(tc.Function.Arguments)) {
					fmt.Fprintf(os.Stderr, "\n[warning: model returned invalid tool arguments for %s: %s]\n",
						tc.Function.Name, truncate(tc.Function.Arguments, 100))
					continue
				}
				validCalls = append(validCalls, tc)
			}

			if len(validCalls) == 0 {
				// Normal text reply (or all tool calls were invalid)
				history = append(history, message{Role: "assistant", Content: reply})
				fmt.Println()
				break
			}

			// Assistant made tool calls — add assistant message then execute each
			history = append(history, message{Role: "assistant", ToolCalls: validCalls})

			for _, tc := range validCalls {
				fmt.Printf("\n[tool: %s(%s)]\n", tc.Function.Name, tc.Function.Arguments)
				result := executeTool(tc.Function.Name, tc.Function.Arguments, workDir)
				fmt.Printf("[result: %s]\n", truncate(result, 200))
				history = append(history, message{
					Role:       "tool",
					Content:    result,
					ToolCallID: tc.ID,
				})
			}
			// Continue loop — send tool results back for the model to respond
		}
	}
}

// parseContentToolCalls extracts tool calls from models that emit them as
// <tool_call>{"name":"...","arguments":{...}}</tool_call> tags in content.
var toolCallTagRe = regexp.MustCompile(`(?s)<tool_call>\s*(\{.+?\})\s*</tool_call>`)

func parseContentToolCalls(content string) []toolCall {
	matches := toolCallTagRe.FindAllStringSubmatch(content, -1)
	if len(matches) == 0 {
		return nil
	}
	var calls []toolCall
	for i, m := range matches {
		var parsed struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal([]byte(m[1]), &parsed); err != nil {
			continue
		}
		// Arguments may be an object (Qwen3 style) or a JSON string (OpenAI style)
		argsStr := string(parsed.Arguments)
		// If it's already an object, use as-is; otherwise it's a string that needs unwrapping
		if len(argsStr) > 0 && argsStr[0] != '{' {
			var s string
			if json.Unmarshal(parsed.Arguments, &s) == nil {
				argsStr = s
			}
		}
		calls = append(calls, toolCall{
			ID:    fmt.Sprintf("content_call_%d", i),
			Type:  "function",
			Index: i,
			Function: functionCall{
				Name:      parsed.Name,
				Arguments: argsStr,
			},
		})
	}
	return calls
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:runeBoundary(s, n)] + "..."
}

// --- Chat with streaming ---

func chat(url, model, apiKey string, messages []message, activeTools []tool) (string, []toolCall, error) {
	reqBody := request{
		Model:    model,
		Messages: messages,
		Tools:    activeTools,
		Stream:   true,
	}
	body, _ := json.Marshal(reqBody)

	req, err := http.NewRequest("POST", url, bytes.NewReader(body))
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return "", nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(b))
	}

	var full strings.Builder
	var accumulatedCalls []toolCall
	reader := bufio.NewReader(resp.Body)

	for {
		line, err := reader.ReadString('\n')
		line = strings.TrimSpace(line)

		if strings.HasPrefix(line, "data: ") {
			data := line[6:]
			if data == "[DONE]" {
				break
			}
			var event streamEvent
			if json.Unmarshal([]byte(data), &event) == nil && len(event.Choices) > 0 {
				d := event.Choices[0].Delta

				// Accumulate text content
				token := d.Content
				if token == "" {
					token = d.ReasoningContent
				}
				if token != "" {
					fmt.Print(token)
					full.WriteString(token)
				}

				// Accumulate tool calls from streamed deltas.
				// Each delta chunk has an index indicating which tool call it belongs to.
				for _, tc := range d.ToolCalls {
					// Grow slice to fit the index
					for tc.Index >= len(accumulatedCalls) {
						accumulatedCalls = append(accumulatedCalls, toolCall{})
					}
					acc := &accumulatedCalls[tc.Index]
					if tc.ID != "" {
						acc.ID = tc.ID
						acc.Index = tc.Index
						acc.Type = tc.Type
					}
					if tc.Function.Name != "" {
						acc.Function.Name = tc.Function.Name
					}
					acc.Function.Arguments += tc.Function.Arguments
				}
			}
		}

		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return full.String(), nil, err
		}
	}

	return full.String(), accumulatedCalls, nil
}
