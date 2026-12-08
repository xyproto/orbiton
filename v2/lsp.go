package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/xyproto/files"
	"github.com/xyproto/mode"
	"github.com/xyproto/vt"
)

// needsWorkspaceSetup checks if the mode needs special LSP handling
func needsWorkspaceSetup(m mode.Mode) bool {
	return m == mode.Brim || m == mode.C || m == mode.Cpp || m == mode.Gleam || m == mode.Rust
}

// slowToWarmUp checks if the language server may need a few seconds before it
// can answer the first completion request. nixd evaluates nixpkgs first.
func slowToWarmUp(m mode.Mode) bool {
	return needsWorkspaceSetup(m) || m == mode.Nix
}

// LSPClient manages communication with a language server
type LSPClient struct {
	stdin          io.WriteCloser
	stdout         io.ReadCloser
	stderr         io.ReadCloser
	cmd            *exec.Cmd
	responses      map[int]chan map[string]any // pending requests, guarded by responsesMutex
	closed         chan struct{}               // closed by readLoop when the connection is lost
	initOptions    map[string]any              // extra initializationOptions, ie. the nixpkgs expression for nixd
	workspaceRoot  string
	openedURI      string
	linkedProjects []any // inline rust-project.json objects for standalone Rust files
	openedVersion  int
	requestID      int
	mutex          sync.Mutex
	readyMutex     sync.Mutex // serializes readiness checks
	responsesMutex sync.Mutex
	documentMutex  sync.Mutex // serializes document syncs and the requests that depend on them
	running        bool
	initialized    bool
	ready          atomic.Bool // the server has answered requests
}

// errLSPStillStarting is returned when a language server is running but not ready yet
var errLSPStillStarting = errors.New("still starting")

// needsReadinessCheck returns true for language servers that accept the initialize request
// long before they can answer other requests
func needsReadinessCheck(m mode.Mode) bool {
	return m == mode.Brim || m == mode.C || m == mode.Cpp || m == mode.Rust
}

// checkReady returns true if the language server answers requests, and remembers it
func (lsp *LSPClient) checkReady(m mode.Mode) bool {
	lsp.readyMutex.Lock()
	defer lsp.readyMutex.Unlock()
	if !lsp.ready.Load() && lsp.initialized && (!needsReadinessCheck(m) || lsp.TestReady(m)) {
		lsp.ready.Store(true)
	}
	return lsp.ready.Load()
}

// isReady returns true if the language server has been found to answer requests
func (lsp *LSPClient) isReady() bool {
	return lsp.ready.Load()
}

// waitUntilReady waits for the language server to answer requests. A server that is still not
// ready when lspReadyTimeout has passed is kept running, so that the next attempt can use it
// once it has warmed up, instead of starting from scratch.
func waitUntilReady(ctx context.Context, client *LSPClient, m mode.Mode) (*LSPClient, error) {
	deadline := time.Now().Add(lspReadyTimeout)
	for {
		if client.checkReady(m) {
			return client, nil
		}
		if !client.running {
			return nil, errors.New("the language server stopped")
		}
		if time.Now().After(deadline) {
			return nil, errLSPStillStarting
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// LSPCompletionItem represents a single completion suggestion
type LSPCompletionItem struct {
	Documentation any `json:"documentation"` // Can be string or object
	TextEdit      *struct {
		NewText string `json:"newText"`
		Range   struct {
			Start struct {
				Line      int `json:"line"`
				Character int `json:"character"`
			} `json:"start"`
			End struct {
				Line      int `json:"line"`
				Character int `json:"character"`
			} `json:"end"`
		} `json:"range"`
	} `json:"textEdit"`
	Label            string `json:"label"`
	Detail           string `json:"detail"`
	InsertText       string `json:"insertText"`
	FilterText       string `json:"filterText"`
	SortText         string `json:"sortText"`
	Kind             int    `json:"kind"`
	InsertTextFormat int    `json:"insertTextFormat"`
	Preselect        bool   `json:"preselect"`
}

// LSPCompletionList represents a list of completions
type LSPCompletionList struct {
	Items        []LSPCompletionItem `json:"items"`
	IsIncomplete bool                `json:"isIncomplete"`
}

// LSPLocation represents a location in a file
type LSPLocation struct {
	URI   string `json:"uri"`
	Range struct {
		Start struct {
			Line      int `json:"line"`
			Character int `json:"character"`
		} `json:"start"`
		End struct {
			Line      int `json:"line"`
			Character int `json:"character"`
		} `json:"end"`
	} `json:"range"`
}

type scoredItem struct {
	item  LSPCompletionItem
	score int
}

// lineUpToX returns the content of the given line up to position x
func (e *Editor) lineUpToX(line, x int) string {
	if lineRunes, ok := e.lines[line]; ok {
		if x >= 0 && x <= len(lineRunes) {
			return string(lineRunes[:x])
		}
		return string(lineRunes)
	}
	return ""
}

// isCompletionIdentRune reports whether r can be part of an identifier that is being
// completed. Nix attribute names may also contain dashes and single quotes.
func isCompletionIdentRune(r rune, m mode.Mode) bool {
	if r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) {
		return true
	}
	return m == mode.Nix && (r == '-' || r == '\'')
}

// completionPrefix returns the identifier being typed, whether it follows a member
// access operator (".", "->" or "::") and the identifier in front of that operator.
// Only the tokens right before the cursor count, so an earlier dot on the line,
// like "s.alpha + pri", does not end up as part of the prefix.
func completionPrefix(lineUpToCursor string, m mode.Mode) (string, bool, string) {
	runes := []rune(lineUpToCursor)
	start := len(runes)
	for start > 0 && isCompletionIdentRune(runes[start-1], m) {
		start--
	}
	prefix := string(runes[start:])

	opLen := 0
	switch {
	case start >= 2 && runes[start-2] == ':' && runes[start-1] == ':':
		opLen = 2
	case start >= 2 && runes[start-2] == '-' && runes[start-1] == '>':
		opLen = 2
	case start >= 1 && runes[start-1] == '.':
		opLen = 1
	}
	if opLen == 0 {
		return prefix, false, ""
	}

	ownerEnd := start - opLen
	ownerStart := ownerEnd
	for ownerStart > 0 && isCompletionIdentRune(runes[ownerStart-1], m) {
		ownerStart--
	}
	return prefix, true, string(runes[ownerStart:ownerEnd])
}

// isMemberAccess reports whether the prefix being completed follows a
// member access operator (".", "->" or "::").
func isMemberAccess(lineUpToCursor string) bool {
	_, member, _ := completionPrefix(lineUpToCursor, mode.Blank)
	return member
}

// lspSnippetPlaceholder matches LSP snippet placeholders like ${1:name}, ${0}, $1, $0.
var lspSnippetPlaceholder = regexp.MustCompile(`\$\{\d+(?::[^}]*)?\}|\$\d+`)

// stripLSPSnippetPlaceholders removes LSP snippet placeholders from the given text.
// Some language servers return snippet syntax even when snippetSupport is false.
func stripLSPSnippetPlaceholders(s string) string {
	if !strings.Contains(s, "$") {
		return s
	}
	return lspSnippetPlaceholder.ReplaceAllString(s, "")
}

const (
	lspInitTimeout           = 60 * time.Second
	lspReadyTimeout          = 30 * time.Second
	lspCompletionTimeout     = 30 * time.Second
	lspCompletionWaitTimeout = 10 * time.Second
	lspDefinitionTimeout     = 200 * time.Millisecond
	lspShutdownTimeout       = 2 * time.Second
)

// LSP CompletionItemKind constants (from the LSP specification)
const (
	lspKindText          = 1
	lspKindMethod        = 2
	lspKindFunction      = 3
	lspKindConstructor   = 4
	lspKindField         = 5
	lspKindVariable      = 6
	lspKindClass         = 7
	lspKindInterface     = 8
	lspKindModule        = 9
	lspKindProperty      = 10
	lspKindUnit          = 11
	lspKindValue         = 12
	lspKindEnum          = 13
	lspKindKeyword       = 14
	lspKindSnippet       = 15
	lspKindColor         = 16
	lspKindFile          = 17
	lspKindReference     = 18
	lspKindFolder        = 19
	lspKindEnumMember    = 20
	lspKindConstant      = 21
	lspKindStruct        = 22
	lspKindEvent         = 23
	lspKindOperator      = 24
	lspKindTypeParameter = 25
)

// lspClientKey generates a unique key for an LSP client based on mode and workspace
func lspClientKey(m mode.Mode, workspaceRoot string) string {
	return fmt.Sprintf("%d:%s", m, workspaceRoot)
}

var (
	lspClients     = make(map[string]*LSPClient) // key is "mode:workspaceRoot"
	lspMutex       sync.Mutex
	lspTriggered   = make(map[string]bool)   // keys with a background TriggerLSPInitialization in progress
	lspTempDirs    = make(map[string]string) // file path -> temp directory
	lspFileMapping = make(map[string]string) // original file path -> temp workspace file path
)

// LSPConfig holds configuration for a language server
type LSPConfig struct {
	Command         string
	Args            []string
	LanguageID      string
	RootMarkerFiles []string
	FileExtensions  []string
}

// Language server configurations
var lspConfigs = map[mode.Mode]LSPConfig{
	mode.Go: {
		Command:         "gopls",
		Args:            []string{},
		LanguageID:      "go",
		RootMarkerFiles: []string{"go.mod", "go.work"},
		FileExtensions:  []string{".go"},
	},
	mode.Rust: {
		Command:         "rust-analyzer",
		Args:            []string{},
		LanguageID:      "rust",
		RootMarkerFiles: []string{"Cargo.toml", "Cargo.lock", "rust-project.json"},
		FileExtensions:  []string{".rs"},
	},
	mode.Brim: {
		Command:         "clangd",
		Args:            []string{"--background-index"},
		LanguageID:      "c",
		RootMarkerFiles: []string{"compile_commands.json", ".clangd", "CMakeLists.txt", "Makefile"},
		FileExtensions:  []string{".b", ".c", ".h"},
	},
	mode.C: {
		Command:         "clangd",
		Args:            []string{"--background-index"},
		LanguageID:      "c",
		RootMarkerFiles: []string{"compile_commands.json", ".clangd", "CMakeLists.txt", "Makefile"},
		FileExtensions:  []string{".c", ".h"},
	},
	mode.Cpp: {
		Command:         "clangd",
		Args:            []string{"--background-index"},
		LanguageID:      "cpp",
		RootMarkerFiles: []string{"compile_commands.json", ".clangd", "CMakeLists.txt", "Makefile"},
		FileExtensions:  []string{".cpp", ".cc", ".cxx", ".c++", ".hpp", ".hh", ".hxx", ".h++", ".h"},
	},
	mode.Nix: {
		Command:         "nixd",
		Args:            []string{},
		LanguageID:      "nix",
		RootMarkerFiles: []string{"flake.nix", "default.nix", "shell.nix", ".git"},
		FileExtensions:  []string{".nix"},
	},
	mode.Python: {
		Command:         "pyright-langserver",
		Args:            []string{"--stdio"},
		LanguageID:      "python",
		RootMarkerFiles: []string{"setup.py", "pyproject.toml", "requirements.txt", ".git"},
		FileExtensions:  []string{".py"},
	},
	mode.Zig: {
		Command:         "zls",
		Args:            []string{"--disable-lsp-logs"},
		LanguageID:      "zig",
		RootMarkerFiles: []string{"build.zig", "build.zig.zon", "zls.json", ".git"},
		FileExtensions:  []string{".zig"},
	},
	mode.Gleam: {
		Command:         "gleam",
		Args:            []string{"lsp"},
		LanguageID:      "gleam",
		RootMarkerFiles: []string{"gleam.toml"},
		FileExtensions:  []string{".gleam"},
	},
	mode.Haskell: {
		Command:         "haskell-language-server-wrapper",
		Args:            []string{"--lsp"},
		LanguageID:      "haskell",
		RootMarkerFiles: []string{"hie.yaml", "*.cabal", "cabal.project", "stack.yaml", ".git"},
		FileExtensions:  []string{".hs"},
	},
	mode.Lua: {
		Command:         "lua-language-server",
		Args:            []string{},
		LanguageID:      "lua",
		RootMarkerFiles: []string{".luarc.json", ".luarc.jsonc", ".luacheckrc", ".git"},
		FileExtensions:  []string{".lua"},
	},
	mode.Ruby: {
		Command:         "ruby-lsp",
		Args:            []string{},
		LanguageID:      "ruby",
		RootMarkerFiles: []string{"Gemfile", ".ruby-version", ".git"},
		FileExtensions:  []string{".rb"},
	},
	mode.Shell: {
		Command:         "bash-language-server",
		Args:            []string{"start"},
		LanguageID:      "shellscript",
		RootMarkerFiles: []string{".git"},
		FileExtensions:  []string{".sh", ".bash"},
	},
	mode.Odin: {
		Command:         "ols",
		Args:            []string{},
		LanguageID:      "odin",
		RootMarkerFiles: []string{"ols.json", ".git"},
		FileExtensions:  []string{".odin"},
	},
}

// Fallback language servers, in prioritized order
var lspFallbacks = map[mode.Mode][]LSPConfig{
	mode.Python: {{Command: "pylsp", Args: []string{}}},
	mode.Nix:    {{Command: "nil", Args: []string{}}},
}

// lspServerFor returns the language server command and arguments for the given mode,
// including fallbacks. The last return value is false if none was found in the PATH.
func lspServerFor(m mode.Mode) (string, []string, bool) {
	config, ok := lspConfigs[m]
	if !ok {
		return "", nil, false
	}
	if files.WhichCached(config.Command) != "" {
		return config.Command, config.Args, true
	}
	for _, fallback := range lspFallbacks[m] {
		if files.WhichCached(fallback.Command) != "" {
			return fallback.Command, fallback.Args, true
		}
	}
	return config.Command, config.Args, false
}

// nixpkgsAvailable checks if <nixpkgs> is likely to be resolvable. Handing nixd an
// expression that can not be evaluated takes down its evaluator on every completion.
func nixpkgsAvailable() bool {
	if strings.Contains(os.Getenv("NIX_PATH"), "nixpkgs") {
		return true
	}
	candidates := []string{"/nix/var/nix/profiles/per-user/root/channels/nixpkgs"}
	if homeDir, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(homeDir, ".nix-defexpr", "channels", "nixpkgs"))
	}
	for _, dir := range candidates {
		if _, err := os.Stat(dir); err == nil {
			return true
		}
	}
	return false
}

// nixpkgsExpr returns a Nix expression for a nixpkgs package set, or an empty string
// if none is available. Flakes use their own input, to match the pinned revision.
func nixpkgsExpr(workspaceRoot string) string {
	if _, err := os.Stat(filepath.Join(workspaceRoot, "flake.nix")); err == nil {
		return fmt.Sprintf("(builtins.getFlake %q).inputs.nixpkgs.legacyPackages.${builtins.currentSystem}", workspaceRoot)
	}
	if nixpkgsAvailable() {
		return "import <nixpkgs> { }"
	}
	return ""
}

// nixosOptionsExpr returns a Nix expression for the NixOS options of this machine,
// for completing option names in configuration.nix. Empty if /etc/nixos is not a flake.
func nixosOptionsExpr() string {
	if _, err := os.Stat("/etc/nixos/flake.nix"); err != nil {
		return ""
	}
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		return ""
	}
	return fmt.Sprintf("(builtins.getFlake \"/etc/nixos\").nixosConfigurations.%q.options", hostname)
}

// lspInitializationOptions returns the initializationOptions for the given language
// server, or nil. nixd can not complete from nixpkgs without being told to evaluate it.
func lspInitializationOptions(m mode.Mode, command, workspaceRoot string) map[string]any {
	if m != mode.Nix || command != "nixd" {
		return nil
	}
	options := map[string]any{}
	if expr := nixpkgsExpr(workspaceRoot); expr != "" {
		options["nixpkgs"] = map[string]any{"expr": expr}
	}
	for _, formatter := range []string{"nixfmt", "alejandra", "nixpkgs-fmt"} {
		if files.WhichCached(formatter) != "" {
			options["formatting"] = map[string]any{"command": []string{formatter}}
			break
		}
	}
	if expr := nixosOptionsExpr(); expr != "" {
		options["options"] = map[string]any{
			"nixos": map[string]any{"expr": expr},
		}
	}
	return options
}

// NewLSPClient creates a new LSP client for the given language server command
func NewLSPClient(serverCmd string, args []string, workspaceRoot string) (*LSPClient, error) {
	cmd := exec.Command(serverCmd, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	client := &LSPClient{
		cmd:           cmd,
		stdin:         stdin,
		stdout:        stdout,
		stderr:        stderr,
		responses:     make(map[int]chan map[string]any),
		closed:        make(chan struct{}),
		requestID:     0,
		running:       true,
		initialized:   false,
		workspaceRoot: workspaceRoot,
	}
	go client.readLoop()
	// Drain stderr. A bufio.Scanner would stop at a >64k line, blocking the server.
	go func() {
		_, _ = io.Copy(io.Discard, stderr)
	}()
	return client, nil
}

// writeMessage writes a JSON-RPC message with proper headers
func (lsp *LSPClient) writeMessage(message map[string]any) error {
	body, err := json.Marshal(message)
	if err != nil {
		return err
	}
	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(body))
	if _, err := lsp.stdin.Write([]byte(header)); err != nil {
		return err
	}
	if _, err := lsp.stdin.Write(body); err != nil {
		return err
	}
	return nil
}

// sendNotification sends a JSON-RPC notification (no response expected)
func (lsp *LSPClient) sendNotification(method string, params any) error {
	lsp.mutex.Lock()
	defer lsp.mutex.Unlock()

	if !lsp.running {
		return errors.New("LSP client not running")
	}
	notification := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	}
	return lsp.writeMessage(notification)
}

// sendRequest sends a JSON-RPC request to the language server
func (lsp *LSPClient) sendRequest(method string, params any) (int, error) {
	lsp.mutex.Lock()
	defer lsp.mutex.Unlock()

	if !lsp.running {
		return 0, errors.New("LSP client not running")
	}
	lsp.requestID++
	id := lsp.requestID
	lsp.responsesMutex.Lock()
	lsp.responses[id] = make(chan map[string]any, 1)
	lsp.responsesMutex.Unlock()
	request := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}
	if err := lsp.writeMessage(request); err != nil {
		lsp.responsesMutex.Lock()
		delete(lsp.responses, id)
		lsp.responsesMutex.Unlock()
		return 0, err
	}
	return id, nil
}

// readLoop is a persistent background goroutine that reads LSP messages from
// stdout and passes each response to the request that is waiting for it.
// It exits when stdout is closed or returns an error.
func (lsp *LSPClient) readLoop() {
	defer close(lsp.closed)
	reader := bufio.NewReader(lsp.stdout)
	for {
		headers := make(map[string]string)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimSpace(line)
			if line == "" {
				break
			}
			parts := strings.SplitN(line, ": ", 2)
			if len(parts) == 2 {
				headers[parts[0]] = parts[1]
			}
		}
		contentLength := 0
		if cl, ok := headers["Content-Length"]; ok {
			fmt.Sscanf(cl, "%d", &contentLength)
		}
		if contentLength == 0 {
			continue
		}
		body := make([]byte, contentLength)
		if _, err := io.ReadFull(reader, body); err != nil {
			return
		}
		var result map[string]any
		if err := json.Unmarshal(body, &result); err != nil {
			continue
		}
		// Answered here, not in readResponse, since servers may block on the
		// reply while nothing is waiting for a response
		if method, hasMethod := result["method"].(string); hasMethod {
			if reqID, hasID := result["id"]; hasID {
				lsp.answerServerRequest(method, reqID, result["params"])
			}
			continue // notifications are not handled yet
		}
		idVal, hasID := result["id"]
		if !hasID {
			continue
		}
		id, ok := idVal.(float64)
		if !ok {
			continue
		}
		lsp.responsesMutex.Lock()
		ch, waiting := lsp.responses[int(id)]
		delete(lsp.responses, int(id))
		lsp.responsesMutex.Unlock()
		if waiting {
			ch <- result
		}
	}
}

// answerServerRequest replies to a request from the language server. workspace/configuration
// needs one settings object per requested item, which is how nixd picks up its nixpkgs expression.
func (lsp *LSPClient) answerServerRequest(method string, reqID, params any) {
	var result any
	if method == "workspace/configuration" {
		items := []any{}
		if paramMap, ok := params.(map[string]any); ok {
			if requested, ok := paramMap["items"].([]any); ok {
				items = requested
			}
		}
		settings := make([]any, 0, len(items))
		for range items {
			if len(lsp.initOptions) > 0 {
				settings = append(settings, lsp.initOptions)
			} else {
				settings = append(settings, map[string]any{})
			}
		}
		result = settings
	}
	lsp.mutex.Lock()
	defer lsp.mutex.Unlock()
	if !lsp.running {
		return
	}
	lsp.writeMessage(map[string]any{
		"jsonrpc": "2.0",
		"id":      reqID,
		"result":  result,
	})
}

// readResponse waits for the JSON-RPC response to the request with the given ID.
// It gives up when the timeout has passed or the context is canceled.
func (lsp *LSPClient) readResponse(ctx context.Context, id int, timeout time.Duration) (map[string]any, error) {
	lsp.responsesMutex.Lock()
	ch, ok := lsp.responses[id]
	lsp.responsesMutex.Unlock()
	if !ok {
		return nil, fmt.Errorf("no pending LSP request with id %d", id)
	}
	defer func() {
		lsp.responsesMutex.Lock()
		delete(lsp.responses, id)
		lsp.responsesMutex.Unlock()
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case result := <-ch:
		return result, nil
	case <-lsp.closed:
		lsp.mutex.Lock()
		lsp.running = false
		lsp.openedURI = ""
		lsp.mutex.Unlock()
		return nil, errors.New("LSP connection closed")
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, errors.New("timeout reading LSP response")
	}
}

// Initialize sends the initialize request to the language server
func (lsp *LSPClient) Initialize() error {
	params := map[string]any{
		"processId": os.Getpid(),
		"rootUri":   "file://" + lsp.workspaceRoot,
		"rootPath":  lsp.workspaceRoot,
		"capabilities": map[string]any{
			"workspace": map[string]any{
				// nixd fetches its configuration with workspace/configuration and
				// gives up on completions entirely if the client can not serve it
				"configuration": true,
				"didChangeConfiguration": map[string]any{
					"dynamicRegistration": true,
				},
			},
			"textDocument": map[string]any{
				"completion": map[string]any{
					"completionItem": map[string]any{
						"snippetSupport": false,
					},
				},
			},
		},
	}
	initOptions := make(map[string]any, len(lsp.initOptions)+1)
	maps.Copy(initOptions, lsp.initOptions)
	if len(lsp.linkedProjects) > 0 {
		initOptions["linkedProjects"] = lsp.linkedProjects
	}
	if len(initOptions) > 0 {
		params["initializationOptions"] = initOptions
	}
	if id, err := lsp.sendRequest("initialize", params); err != nil {
		return err
	} else if _, err := lsp.readResponse(context.Background(), id, lspInitTimeout); err != nil {
		return err
	}
	if err := lsp.sendNotification("initialized", map[string]any{}); err != nil {
		return err
	}
	// nixd and others only pick up the configuration if it also arrives as a notification
	if len(lsp.initOptions) > 0 {
		lsp.sendNotification("workspace/didChangeConfiguration", map[string]any{
			"settings": lsp.initOptions,
		})
	}
	lsp.initialized = true
	return nil
}

// TestReady checks if the language server is ready to serve requests
func (lsp *LSPClient) TestReady(m mode.Mode) bool {
	if !lsp.initialized {
		return false
	}
	// use workspace/symbol as a lightweight ping
	if needsWorkspaceSetup(m) {
		params := map[string]any{
			"query": "",
		}
		id, err := lsp.sendRequest("workspace/symbol", params)
		if err != nil {
			return false
		}
		_, err = lsp.readResponse(context.Background(), id, 500*time.Millisecond)
		return err == nil
	}
	// For other languages, assume ready after initialization
	return true
}

// DidOpen notifies the language server that a document was opened
func (lsp *LSPClient) DidOpen(uri, languageID, text string) error {
	params := map[string]any{
		"textDocument": map[string]any{
			"uri":        uri,
			"languageId": languageID,
			"version":    1,
			"text":       text,
		},
	}
	return lsp.sendNotification("textDocument/didOpen", params)
}

// DidChange notifies the language server that a document was changed
func (lsp *LSPClient) DidChange(uri, text string, version int) error {
	params := map[string]any{
		"textDocument": map[string]any{
			"uri":     uri,
			"version": version,
		},
		"contentChanges": []map[string]any{
			{"text": text},
		},
	}
	return lsp.sendNotification("textDocument/didChange", params)
}

// GetCompletions requests completions at the given position
func (lsp *LSPClient) GetCompletions(ctx context.Context, uri string, line, character int, triggerCharacter string) ([]LSPCompletionItem, error) {
	if !lsp.initialized {
		return nil, errors.New("LSP client not initialized")
	}
	params := map[string]any{
		"textDocument": map[string]any{
			"uri": uri,
		},
		"position": map[string]any{
			"line":      line,
			"character": character,
		},
	}
	// add completion context
	if triggerCharacter != "" {
		params["context"] = map[string]any{
			"triggerKind":      2, // TriggerCharacter
			"triggerCharacter": triggerCharacter,
		}
	} else {
		params["context"] = map[string]any{
			"triggerKind": 1, // Invoked manually
		}
	}
	id, err := lsp.sendRequest("textDocument/completion", params)
	if err != nil {
		return nil, err
	}
	response, err := lsp.readResponse(ctx, id, lspCompletionTimeout)
	if err != nil {
		return nil, err
	}
	resultData, ok := response["result"]
	if !ok {
		if errorData, hasError := response["error"]; hasError {
			return nil, fmt.Errorf("LSP error: %v", errorData)
		}
		return nil, errors.New("no result in completion response")
	}
	if resultData == nil {
		return []LSPCompletionItem{}, nil
	}
	resultBytes, err := json.Marshal(resultData)
	if err != nil {
		return nil, err
	}
	var completionList LSPCompletionList
	if err := json.Unmarshal(resultBytes, &completionList); err == nil {
		if len(completionList.Items) > 0 {
			return completionList.Items, nil
		}
		return []LSPCompletionItem{}, nil
	}
	var items []LSPCompletionItem
	if err := json.Unmarshal(resultBytes, &items); err == nil && len(items) > 0 {
		return items, nil
	}
	return []LSPCompletionItem{}, nil
}

// GetDefinition requests the definition location for a symbol at the given position
func (lsp *LSPClient) GetDefinition(uri string, line, character int, timeout time.Duration) (*LSPLocation, error) {
	if !lsp.initialized {
		return nil, errors.New("LSP client not initialized")
	}
	params := map[string]any{
		"textDocument": map[string]any{
			"uri": uri,
		},
		"position": map[string]any{
			"line":      line,
			"character": character,
		},
	}
	id, err := lsp.sendRequest("textDocument/definition", params)
	if err != nil {
		return nil, err
	}
	response, err := lsp.readResponse(context.Background(), id, timeout)
	if err != nil {
		return nil, err
	}
	resultData, ok := response["result"]
	if !ok {
		if errorData, hasError := response["error"]; hasError {
			return nil, fmt.Errorf("LSP error: %v", errorData)
		}
		return nil, errors.New("no result in definition response")
	}
	if resultData == nil {
		return nil, errors.New("no definition found")
	}
	resultBytes, err := json.Marshal(resultData)
	if err != nil {
		return nil, err
	}
	// Try single location
	var location LSPLocation
	if err := json.Unmarshal(resultBytes, &location); err == nil && location.URI != "" {
		return &location, nil
	}
	// Try array of locations (take first one)
	var locations []LSPLocation
	if err := json.Unmarshal(resultBytes, &locations); err == nil && len(locations) > 0 {
		return &locations[0], nil
	}
	return nil, errors.New("could not parse definition response")
}

// Shutdown cleanly shuts down the LSP client
func (lsp *LSPClient) Shutdown() error {
	lsp.mutex.Lock()
	if !lsp.running {
		lsp.mutex.Unlock()
		return nil
	}
	lsp.running = false
	lsp.requestID++
	request := map[string]any{
		"jsonrpc": "2.0",
		"id":      lsp.requestID,
		"method":  "shutdown",
		"params":  nil,
	}
	lsp.writeMessage(request)
	notification := map[string]any{
		"jsonrpc": "2.0",
		"method":  "exit",
	}
	lsp.writeMessage(notification)
	lsp.stdin.Close()
	lsp.stdout.Close()
	lsp.stderr.Close()
	lsp.mutex.Unlock()

	if lsp.cmd == nil {
		return nil
	}

	done := make(chan error, 1)
	go func() {
		done <- lsp.cmd.Wait()
	}()

	select {
	case <-done:
	case <-time.After(lspShutdownTimeout):
		if lsp.cmd.Process != nil {
			lsp.cmd.Process.Kill()
		}
	}
	return nil
}

// isAlive checks whether the LSP process is still running by probing stdin
func (lsp *LSPClient) isAlive() bool {
	if lsp.cmd == nil || lsp.cmd.Process == nil {
		return false
	}
	// a harmless notification; fails if the process has died
	err := lsp.sendNotification("$/cancelRequest", map[string]any{"id": -1})
	return err == nil
}

// GetReadyLSPClient returns the LSP client if already running and initialized, or nil
func GetReadyLSPClient(m mode.Mode, workspaceRoot string) *LSPClient {
	lspMutex.Lock()
	defer lspMutex.Unlock()

	key := lspClientKey(m, workspaceRoot)
	if client, exists := lspClients[key]; exists && client != nil && client.running && client.initialized && client.isReady() {
		if !client.isAlive() {
			client.running = false
			delete(lspClients, key)
			return nil
		}
		return client
	}
	return nil
}

// GetOrCreateLSPClient returns the LSP client for the given mode, creating it if needed
func GetOrCreateLSPClient(ctx context.Context, m mode.Mode, workspaceRoot string, linkedProjects ...any) (*LSPClient, error) {
	key := lspClientKey(m, workspaceRoot)

	lspMutex.Lock()

	if client, exists := lspClients[key]; exists && client != nil && client.running {
		if !client.isAlive() {
			client.running = false
			delete(lspClients, key)
		} else {
			// the server is ready, starting up for another caller, or kept from an attempt that
			// timed out, so wait for it instead of starting another one
			lspMutex.Unlock()
			return waitUntilReady(ctx, client, m)
		}
	}

	// shut down any client for the same mode but different workspace
	for existingKey, client := range lspClients {
		if strings.HasPrefix(existingKey, fmt.Sprintf("%d:", m)) && existingKey != key {
			if client != nil && client.running {
				client.Shutdown()
			}
			delete(lspClients, existingKey)
		}
	}

	lspMutex.Unlock()

	config, ok := lspConfigs[m]
	if !ok {
		return nil, fmt.Errorf("no LSP configuration for mode %v", m)
	}

	command, args, found := lspServerFor(m)
	if !found {
		return nil, errors.New(config.Command + " is missing")
	}

	client, err := NewLSPClient(command, args, workspaceRoot)
	if err != nil {
		return nil, err
	}
	if len(linkedProjects) > 0 {
		client.linkedProjects = linkedProjects
	}
	client.initOptions = lspInitializationOptions(m, command, workspaceRoot)

	// register the client before initializing it, so that other callers wait for it
	lspMutex.Lock()
	lspClients[key] = client
	lspMutex.Unlock()

	if err := client.Initialize(); err != nil {
		lspMutex.Lock()
		if lspClients[key] == client {
			delete(lspClients, key)
		}
		lspMutex.Unlock()
		client.Shutdown()
		return nil, err
	}

	return waitUntilReady(ctx, client, m)
}

// TriggerLSPInitialization starts LSP initialization in the background if not already running.
// A client that is running but not ready yet is checked again, since the previous attempt
// may have given up waiting while the language server was still warming up.
func TriggerLSPInitialization(m mode.Mode, workspaceRoot string, linkedProjects ...any) {
	key := lspClientKey(m, workspaceRoot)
	lspMutex.Lock()
	if client, exists := lspClients[key]; (exists && client != nil && client.isReady()) || lspTriggered[key] {
		lspMutex.Unlock()
		return
	}
	lspTriggered[key] = true
	lspMutex.Unlock()

	go func() {
		GetOrCreateLSPClient(context.Background(), m, workspaceRoot, linkedProjects...)
		lspMutex.Lock()
		delete(lspTriggered, key)
		lspMutex.Unlock()
	}()
}

// findWorkspaceRoot finds the workspace root directory based on marker files
func findWorkspaceRoot(startPath string, markerFiles []string) string {
	dir := filepath.Dir(startPath)
	for {
		for _, marker := range markerFiles {
			if strings.ContainsAny(marker, "*?[") {
				if matches, _ := filepath.Glob(filepath.Join(dir, marker)); len(matches) > 0 {
					return dir
				}
			} else if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			// reached filesystem root
			return filepath.Dir(startPath)
		}
		dir = parent
	}
}

// hasCargoToml checks if a Cargo.toml exists in the given directory
func hasCargoToml(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "Cargo.toml"))
	return err == nil
}

// rustProjectForFile builds an inline rust-project.json object for a standalone Rust file
func rustProjectForFile(filename string) map[string]any {
	project := map[string]any{
		"crates": []map[string]any{{
			"root_module": filename,
			"edition":     "2021",
			"deps":        []any{},
		}},
	}
	if out, err := exec.Command("rustc", "--print", "sysroot").Output(); err == nil {
		sysrootSrc := filepath.Join(strings.TrimSpace(string(out)), "lib", "rustlib", "src", "rust", "library")
		if _, err := os.Stat(sysrootSrc); err == nil {
			project["sysroot_src"] = sysrootSrc
		}
	}
	return project
}

// ensureCWorkspace creates a temporary workspace for standalone C/C++ files
func ensureCWorkspace(workspaceRoot, filePath string, languageID string) (string, string) {
	// look for an existing compile_commands.json
	dir := filepath.Dir(filePath)
	for {
		compileCommandsPath := filepath.Join(dir, "compile_commands.json")
		if _, err := os.Stat(compileCommandsPath); err == nil {
			// Use this as the workspace
			return dir, filePath
		}
		parent := filepath.Dir(dir)
		if parent == dir || parent == "." || parent == "/" {
			break
		}
		dir = parent
	}
	// create a temporary workspace with compile_commands.json
	lspMutex.Lock()
	if tempDir, exists := lspTempDirs[filePath]; exists {
		lspMutex.Unlock()
		targetPath := filepath.Join(tempDir, filepath.Base(filePath))
		if content, readErr := os.ReadFile(filePath); readErr == nil {
			os.WriteFile(targetPath, content, 0644)
		}
		return tempDir, targetPath
	}
	lspMutex.Unlock()
	tempDir, err := os.MkdirTemp("", "orbiton-clangd-*")
	if err != nil {
		return workspaceRoot, filePath
	}
	targetPath := filepath.Join(tempDir, filepath.Base(filePath))
	if content, readErr := os.ReadFile(filePath); readErr == nil {
		if writeErr := os.WriteFile(targetPath, content, 0644); writeErr != nil {
			os.RemoveAll(tempDir)
			return workspaceRoot, filePath
		}
	} else {
		os.RemoveAll(tempDir)
		return workspaceRoot, filePath
	}
	compileCommandsPath := filepath.Join(tempDir, "compile_commands.json")
	compiler := "clang"
	standard := "-std=c11"
	if languageID == "cpp" {
		compiler = "clang++"
		standard = "-std=c++17"
	}
	absTargetPath, _ := filepath.Abs(targetPath)
	compileCommands := []map[string]any{
		{
			"directory": tempDir,
			"arguments": []string{compiler, standard, "-c", absTargetPath},
			"file":      absTargetPath,
		},
	}
	compileCommandsJSON, _ := json.MarshalIndent(compileCommands, "", "  ")
	if err := os.WriteFile(compileCommandsPath, compileCommandsJSON, 0644); err != nil {
		os.RemoveAll(tempDir)
		return workspaceRoot, filePath
	}
	// track the mapping
	lspMutex.Lock()
	lspFileMapping[filePath] = targetPath
	lspTempDirs[filePath] = tempDir
	lspMutex.Unlock()
	return tempDir, targetPath
}

// hasGleamToml checks if a gleam.toml exists in the given directory
func hasGleamToml(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "gleam.toml"))
	return err == nil
}

// ensureGleamWorkspace creates a temporary Gleam project for standalone files
// and returns the workspace root and the LSP file path within it
func ensureGleamWorkspace(absPath string) (string, string) {
	gleamTmpDir := filepath.Join(userCacheDir, "o", "gleam")
	os.MkdirAll(filepath.Join(gleamTmpDir, "src"), 0o755)
	gleamToml := "name = \"main\"\nversion = \"0.1.0\"\n\n[dependencies]\ngleam_stdlib = \">= 0.44.0 and < 2.0.0\"\n"
	os.WriteFile(filepath.Join(gleamTmpDir, "gleam.toml"), []byte(gleamToml), 0o644)
	targetPath := filepath.Join(gleamTmpDir, "src", "main.gleam")
	if data, err := os.ReadFile(absPath); err == nil {
		os.WriteFile(targetPath, data, 0o644)
	}
	return gleamTmpDir, targetPath
}

// gatherCodebaseStatistics scans files to find usage frequency
func gatherCodebaseStatistics(workspaceRoot string, fileExtensions []string) map[string]int {
	stats := make(map[string]int)
	filepath.WalkDir(workspaceRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == "vendor" || name == "target" || name == "build" || name == ".git" || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		// Check if file has one of the supported extensions
		matchesExtension := false
		for _, ext := range fileExtensions {
			if strings.HasSuffix(path, ext) && !strings.HasSuffix(path, "_test"+ext) {
				matchesExtension = true
				break
			}
		}
		if !matchesExtension {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		text := string(content)
		words := strings.FieldsFunc(text, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '.'
		})
		for _, word := range words {
			if strings.Contains(word, ".") {
				if parts := strings.Split(word, "."); len(parts) == 2 && len(parts[1]) > 0 {
					stats[parts[1]]++
				}
			} else if len(word) > 0 && unicode.IsUpper(rune(word[0])) {
				stats[word]++
			}
		}
		return nil
	})
	return stats
}

// sortAndFilterCompletions sorts completions by relevance
func sortAndFilterCompletions(items []LSPCompletionItem, context string, workspaceRoot string, fileExtensions []string, m mode.Mode) []LSPCompletionItem {
	// what is being typed, and if it follows ie. "pkgs.", "foo->" or "std::"
	rawPrefix, isMemberAccess, packageName := completionPrefix(context, m)
	prefix := strings.ToLower(rawPrefix)

	// Common methods that should be prioritized (especially for Rust)
	commonMethods := map[string]int{
		// Very common String/Vec methods
		"len": 500, "is_empty": 450, "clone": 400, "to_string": 400,
		"as_str": 350, "push": 350, "push_str": 350, "pop": 300,
		"clear": 300, "trim": 300, "split": 300, "chars": 250,
		"bytes": 250, "lines": 250, "contains": 250, "starts_with": 250,
		"ends_with": 250, "replace": 200, "to_lowercase": 200, "to_uppercase": 200,
		"parse": 200, "into": 200, "iter": 200, "collect": 200,
		"map": 180, "filter": 180, "fold": 150, "find": 150,
		"get": 150, "insert": 150, "remove": 150, "extend": 150,
		// Common Option/Result methods
		"unwrap": 200, "expect": 180, "unwrap_or": 180, "unwrap_or_default": 150,
		"is_some": 150, "is_none": 150, "is_ok": 150, "is_err": 150,
		"ok": 150, "err": 150, "and_then": 130, "or_else": 130,
	}

	// Gather codebase statistics
	codebaseStats := gatherCodebaseStatistics(workspaceRoot, fileExtensions)
	// when the cursor sits right after ie. "pkgs.", don't offer "pkgs" itself
	hasDot := isMemberAccess && prefix == ""

	scored := make([]scoredItem, 0, len(items))
	for _, item := range items {
		// Trim whitespace from label for comparison (clangd sometimes adds leading spaces)
		trimmedLabel := strings.TrimSpace(item.Label)

		// Filter by prefix if one exists
		if prefix != "" && !strings.HasPrefix(strings.ToLower(trimmedLabel), prefix) {
			// also match after a dot in the label (e.g. "io.println" matches prefix "pri")
			if dotIdx := strings.LastIndex(trimmedLabel, "."); dotIdx >= 0 {
				if !strings.HasPrefix(strings.ToLower(trimmedLabel[dotIdx+1:]), prefix) {
					continue
				}
			} else {
				continue
			}
		}

		score := 0
		if hasDot && item.Label == packageName {
			continue
		}

		// Boost items that match the prefix more closely
		// e.g., if prefix is "get", "getStdOut" should rank higher than "GenericReader"
		if prefix != "" {
			labelLower := strings.ToLower(trimmedLabel)
			// Give a boost proportional to how much of the prefix matches
			// This helps "getStdOut" rank higher than "GenericReader" when prefix is "ge" or "get"
			matchLen := 0
			for i := 0; i < len(prefix) && i < len(labelLower); i++ {
				if prefix[i] == labelLower[i] {
					matchLen++
				} else {
					break
				}
			}
			score += matchLen * 50 // Boost per matching character
		}

		// Boost common methods (only for member access)
		if isMemberAccess {
			labelLower := strings.ToLower(item.Label)
			if boost, isCommon := commonMethods[labelLower]; isCommon {
				score += boost
			}
			// Also boost items that START with common method prefixes
			for method := range commonMethods {
				if strings.HasPrefix(labelLower, method) && len(labelLower) > len(method) {
					// Partial boost for prefix match (e.g., "getStdOut" matches "get")
					score += commonMethods[method] / 2
					break
				}
			}
		}

		// Use codebase statistics
		if count, found := codebaseStats[item.Label]; found && count > 0 {
			score += count * 50 // Reduced from 100 to balance with other factors
		}

		// Preselect hint from LSP
		if item.Preselect {
			score += 300
		}

		// LSP's sortText contains intelligence about relevance
		if item.SortText != "" {
			// Shorter sortText usually means higher priority
			score += (100 - len(item.SortText))
		}

		// Prioritize by item kind - different priorities for member access vs standalone
		if isMemberAccess {
			// Completing after dot - prioritize methods
			switch item.Kind {
			case lspKindMethod:
				score += 200
			case lspKindField:
				score += 150
			case lspKindFunction:
				score += 100
			case lspKindVariable:
				score += 50
			case lspKindConstant:
				score += 40
			case lspKindStruct:
				score += 30
			case lspKindInterface:
				score += 20
			case lspKindModule:
				score += 10
			}
		} else {
			// Completing standalone identifier - prioritize variables and local items
			switch item.Kind {
			case lspKindVariable:
				score += 500
			case lspKindField:
				score += 400
			case lspKindConstant:
				score += 300
			case lspKindFunction:
				score += 200
			case lspKindStruct:
				score += 150
			case lspKindInterface:
				score += 100
			case lspKindMethod:
				score += 50
			case lspKindModule:
				score += 30
			}
		}

		// For shell scripts, boost builtins/keywords over external commands
		if m == mode.Shell && item.Kind == lspKindKeyword {
			score += 600
		}

		// Penalize complex signatures (more parameters = more complex)
		if item.Detail != "" {
			paramCount := strings.Count(item.Detail, ",") + 1
			if strings.Contains(item.Detail, "(") {
				// Has parameters
				if paramCount > 3 {
					score -= (paramCount - 3) * 20 // Penalize many parameters
				}
			}

			// Penalize complex generics
			genericCount := strings.Count(item.Detail, "<")
			if genericCount > 1 {
				score -= (genericCount - 1) * 30
			}

			// Penalize deprecated items heavily
			detailLower := strings.ToLower(item.Detail)
			if strings.Contains(detailLower, "deprecated") {
				score -= 500
			}

			// Boost simple return types
			if strings.Contains(item.Detail, "-> bool") ||
				strings.Contains(item.Detail, "-> usize") ||
				strings.Contains(item.Detail, "-> &str") {
				score += 30
			}
		}

		// Penalize very long names (usually less common)
		if len(item.Label) > 20 {
			score -= (len(item.Label) - 20) * 5
		}

		// Boost items that exactly match the prefix
		if prefix != "" && strings.HasPrefix(strings.ToLower(item.Label), prefix) {
			score += 2000 // High priority for prefix matches
			// Even higher boost for exact matches
			if strings.ToLower(item.Label) == prefix {
				score += 1000
			}
		}

		scored = append(scored, scoredItem{item, score})
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		// If scores are equal, sort alphabetically
		return scored[i].item.Label < scored[j].item.Label
	})

	// Deduplicate by label - keep only the first (highest scored) occurrence
	seen := make(map[string]bool)
	result := make([]LSPCompletionItem, 0, len(scored))
	for _, s := range scored {
		if !seen[s.item.Label] {
			seen[s.item.Label] = true
			result = append(result, s.item)
		}
	}
	return result
}

// GetLSPCompletions gets LSP completions for the current cursor position
func (e *Editor) GetLSPCompletions() ([]LSPCompletionItem, error) {
	const maxCompletions = 15

	config, ok := lspConfigs[e.mode]
	if !ok {
		return nil, fmt.Errorf("LSP not supported for mode %v", e.mode)
	}

	absPath, err := filepath.Abs(e.filename)
	if err != nil {
		return nil, err
	}

	workspaceRoot := findWorkspaceRoot(absPath, config.RootMarkerFiles)
	lspFilePath := absPath
	var linkedProjects []any
	if e.mode == mode.Rust && !hasCargoToml(workspaceRoot) {
		linkedProjects = []any{rustProjectForFile(filepath.Base(absPath))}
		workspaceRoot = filepath.Dir(absPath)
	} else if e.mode == mode.Brim || e.mode == mode.C || e.mode == mode.Cpp {
		workspaceRoot, lspFilePath = ensureCWorkspace(workspaceRoot, absPath, config.LanguageID)
	} else if e.mode == mode.Gleam && !hasGleamToml(workspaceRoot) {
		workspaceRoot, lspFilePath = ensureGleamWorkspace(absPath)
	}

	client, err := GetOrCreateLSPClient(context.Background(), e.mode, workspaceRoot, linkedProjects...)
	if err != nil {
		return nil, err
	}

	line := int(e.DataY()) // LSP uses 0-indexed lines and characters
	x, err := e.DataX()
	if err != nil {
		x = 0
		// If position is after data, use the line length
		if lineRunes, ok := e.lines[line]; ok {
			x = len(lineRunes)
		}
	}

	currentLine := e.lineUpToX(line, x)
	fileContent := e.String()

	uri := "file://" + lspFilePath
	if needsWorkspaceSetup(e.mode) && lspFilePath != absPath {
		os.WriteFile(lspFilePath, []byte(fileContent), 0644)
	}

	if client.openedURI != uri {
		if err := client.DidOpen(uri, config.LanguageID, fileContent); err != nil {
			client.openedURI = ""
			return nil, err
		}
		client.openedURI = uri
		client.openedVersion = 1
	} else {
		client.openedVersion++
		if err := client.DidChange(uri, fileContent, client.openedVersion); err != nil {
			client.openedURI = ""
			return nil, err
		}
		if slowToWarmUp(e.mode) {
			time.Sleep(50 * time.Millisecond)
		}
	}

	// detect trigger character (only if cursor is immediately after "." or "::")
	var triggerChar string
	if x > 0 && len(currentLine) > 0 {
		lastChar := string(currentLine[len(currentLine)-1])
		if lastChar == "." {
			triggerChar = "."
		} else if len(currentLine) >= 2 && currentLine[len(currentLine)-2:] == "::" {
			triggerChar = ":"
		}
	}

	items, err := client.GetCompletions(context.Background(), uri, line, x, triggerChar)
	if err != nil {
		return nil, err
	}

	items = sortAndFilterCompletions(items, currentLine, workspaceRoot, config.FileExtensions, e.mode)
	if len(items) > maxCompletions {
		items = items[:maxCompletions]
	}

	return items, nil
}

// ShutdownAllLSPClients shuts down all running LSP clients
func ShutdownAllLSPClients() {
	lspMutex.Lock()
	defer lspMutex.Unlock()

	for key, client := range lspClients {
		if client != nil {
			client.Shutdown()
		}
		delete(lspClients, key)
	}

	// clean up temporary workspaces
	seenDirs := make(map[string]bool)
	for key, tempDir := range lspTempDirs {
		if tempDir != "" && !seenDirs[tempDir] {
			os.RemoveAll(tempDir)
			seenDirs[tempDir] = true
		}
		delete(lspTempDirs, key)
	}
}

// ShouldOfferLSPCompletion checks if LSP completion should be offered based on context
func (e *Editor) ShouldOfferLSPCompletion() bool {
	if _, ok := lspConfigs[e.mode]; !ok {
		return false
	}
	if !e.syntaxHighlight {
		return false
	}
	if e.pos.sx <= 0 {
		return false
	}
	leftRune := e.LeftRune()
	if !unicode.IsLetter(leftRune) && !unicode.IsDigit(leftRune) && leftRune != '_' && leftRune != '.' && leftRune != ':' {
		return false
	}

	return true
}

// waitOrQueueKeypress waits until done is closed and returns true, or returns false as soon as
// a key is pressed. Esc is consumed, while other keys are queued for the main loop.
func (e *Editor) waitOrQueueKeypress(tty *vt.TTY, done <-chan struct{}) bool {
	for {
		select {
		case <-done:
			return true
		default:
		}
		if key := tty.ReadKeyTimeout(20 * time.Millisecond); key != "" {
			if key != "c:27" {
				e.queuedKeys = append(e.queuedKeys, key)
			}
			return false
		}
	}
}

// handleLSPCompletion handles LSP-based code completion
func (e *Editor) handleLSPCompletion(c *vt.Canvas, status *StatusBar, tty *vt.TTY, undo *Undo) bool {
	if !e.ShouldOfferLSPCompletion() {
		return false
	}

	// Dismiss any active function description popup to avoid stale overlapping boxes
	e.DismissFunctionDescription()

	config, ok := lspConfigs[e.mode]
	if !ok {
		return false
	}

	// falls back to ie. "nil" for Nix, if "nixd" is missing
	lspCommand, _, found := lspServerFor(e.mode)
	if !found {
		status.SetMessageAfterRedraw(config.Command + " is missing")
		return false
	}

	absPath, err := filepath.Abs(e.filename)
	if err != nil {
		status.SetMessageAfterRedraw(fmt.Sprintf("%s: %v", lspCommand, err))
		return false
	}

	workspaceRoot := findWorkspaceRoot(absPath, config.RootMarkerFiles)

	lspFilePath := absPath
	var linkedProjects []any
	if e.mode == mode.Rust && !hasCargoToml(workspaceRoot) {
		linkedProjects = []any{rustProjectForFile(filepath.Base(absPath))}
		workspaceRoot = filepath.Dir(absPath)
	} else if e.mode == mode.Brim || e.mode == mode.C || e.mode == mode.Cpp {
		workspaceRoot, lspFilePath = ensureCWorkspace(workspaceRoot, absPath, config.LanguageID)
	} else if e.mode == mode.Gleam && !hasGleamToml(workspaceRoot) {
		workspaceRoot, lspFilePath = ensureGleamWorkspace(absPath)
	}

	isNewClient := GetReadyLSPClient(e.mode, workspaceRoot) == nil

	var quitSpinner chan bool
	var spinnerActive bool

	startSpinner := func(msg string) {
		if spinnerActive {
			return
		}
		if msg != "" {
			status.SetMessage(msg)
			status.Show(c, e)
		}
		const cursorAfterText = true
		quitSpinner = e.Spinner(c, tty, "", "Canceled", 750*time.Millisecond, e.MenuTextColor, cursorAfterText)
		spinnerActive = true
	}

	stopSpinner := func() {
		if spinnerActive {
			quitSpinner <- true
			spinnerActive = false
			c.Draw()
		}
	}
	defer stopSpinner()

	if isNewClient {
		startSpinner(fmt.Sprintf("Starting %s, press Esc to cancel", lspCommand))
	} else {
		startSpinner("")
	}

	line := int(e.DataY())
	x, err := e.DataX()
	if err != nil {
		x = 0
		if lineRunes, ok := e.lines[line]; ok {
			x = len(lineRunes)
		}
	}

	currentLine := e.lineUpToX(line, x)
	fileContent := e.String()

	// check if completing right after a trigger character
	var needsPlaceholder bool
	if x > 0 && x <= len(currentLine) {
		lastChar := currentLine[len(currentLine)-1]
		if lastChar == '.' || (len(currentLine) >= 2 && lastChar == ':') {
			needsPlaceholder = true
		}
	}

	// for Zig, add a placeholder identifier to help the LSP with incomplete syntax
	if needsPlaceholder && e.mode == mode.Zig {
		// Insert placeholder "X" at the cursor position
		lines := strings.Split(fileContent, "\n")
		if line >= 0 && line < len(lines) {
			currentLineStr := lines[line]
			if x >= 0 && x <= len(currentLineStr) {
				lines[line] = currentLineStr[:x] + "X" + currentLineStr[x:]
				fileContent = strings.Join(lines, "\n")
			}
		}
	}

	// detect trigger character (only if cursor is immediately after "." or "::")
	var triggerChar string
	if x > 0 && len(currentLine) > 0 {
		lastChar := string(currentLine[len(currentLine)-1])
		if lastChar == "." {
			triggerChar = "."
		} else if len(currentLine) >= 2 && currentLine[len(currentLine)-2:] == "::" {
			triggerChar = ":"
		}
	}

	m := e.mode
	uri := "file://" + lspFilePath

	// talk to the language server in the background, so that a keypress can cancel the wait
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var (
		items      []LSPCompletionItem
		errMessage string
		done       = make(chan struct{})
	)

	go func() {
		defer close(done)

		client, err := GetOrCreateLSPClient(ctx, m, workspaceRoot, linkedProjects...)
		if errors.Is(err, errLSPStillStarting) {
			errMessage = fmt.Sprintf("%s is still starting, press Tab again in a moment", lspCommand)
			return
		}
		if err != nil {
			errMessage = fmt.Sprintf("Could not launch %s: %v", lspCommand, err)
			return
		}
		if !client.initialized {
			errMessage = fmt.Sprintf("%s is not responding", lspCommand)
			return
		}

		client.documentMutex.Lock()
		defer client.documentMutex.Unlock()

		if ctx.Err() != nil {
			return
		}

		// update the physical file in temp workspace, if any
		if needsWorkspaceSetup(m) && lspFilePath != absPath {
			os.WriteFile(lspFilePath, []byte(fileContent), 0644)
		}

		if client.openedURI != uri {
			if err := client.DidOpen(uri, config.LanguageID, fileContent); err != nil {
				client.openedURI = ""
				errMessage = fmt.Sprintf("%s error: %v", lspCommand, err)
				return
			}
			client.openedURI = uri
			client.openedVersion = 1
		} else {
			client.openedVersion++
			if err := client.DidChange(uri, fileContent, client.openedVersion); err != nil {
				client.openedURI = ""
				errMessage = fmt.Sprintf("%s error: %v", lspCommand, err)
				return
			}
			if slowToWarmUp(m) {
				time.Sleep(50 * time.Millisecond)
			}
		}

		// request completions, retrying until timeout for language servers that are slow to warm up
		// and also for the first request to a freshly started server, since ie. bash-language-server
		// answers with an empty list until it has fetched its configuration from the client
		completionDeadline := time.Now().Add(lspCompletionWaitTimeout)
		retryDelay := 500 * time.Millisecond
		mayRetry := isNewClient || slowToWarmUp(m)

		for {
			items, err = client.GetCompletions(ctx, uri, line, x, triggerChar)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				client.openedURI = ""
				errMessage = fmt.Sprintf("%s error: %v", lspCommand, err)
				return
			}

			// filter out the placeholder added for Zig
			if needsPlaceholder && m == mode.Zig {
				filtered := make([]LSPCompletionItem, 0, len(items))
				for _, item := range items {
					if item.Label != "X" {
						filtered = append(filtered, item)
					}
				}
				items = filtered
			}

			items = sortAndFilterCompletions(items, currentLine, workspaceRoot, config.FileExtensions, m)

			if len(items) > 0 || !mayRetry || !time.Now().Add(retryDelay).Before(completionDeadline) {
				return
			}

			select {
			case <-ctx.Done():
				return
			case <-time.After(retryDelay):
			}
		}
	}()

	if !e.waitOrQueueKeypress(tty, done) {
		cancel()
		stopSpinner()
		const drawLines = true
		e.FullResetRedraw(c, status, drawLines, false)
		status.SetMessage("Canceled")
		status.Show(c, e)
		return false
	}

	if errMessage != "" {
		stopSpinner()
		status.SetMessageAfterRedraw(errMessage)
		return false
	}

	if len(items) > 10 {
		items = items[:10]
	}

	if len(items) == 0 {
		stopSpinner()
		const drawLines = true
		e.FullResetRedraw(c, status, drawLines, false)
		c.Draw()
		status.SetMessage("No completions found")
		status.Show(c, e)
		return false
	}

	// find the maximum label length for column alignment
	maxLabelLen := 0
	for _, item := range items {
		labelLen := len(item.Label)

		// for C/C++/Python, measure only the function name part
		if (e.mode == mode.Brim || e.mode == mode.C || e.mode == mode.Cpp || e.mode == mode.Python) && strings.Contains(item.Label, "(") {
			trimmedLabel := strings.TrimSpace(item.Label)
			if parenIdx := strings.Index(trimmedLabel, "("); parenIdx > 0 {
				labelLen = len(trimmedLabel[:parenIdx])
			}
		}

		if labelLen > maxLabelLen {
			maxLabelLen = labelLen
		}
	}

	// build menu choices with column alignment
	choices := make([]string, 0, len(items))
	for _, item := range items {
		label := item.Label

		// special formatting for C/C++/Python functions
		if (e.mode == mode.Brim || e.mode == mode.C || e.mode == mode.Cpp || e.mode == mode.Python) && strings.Contains(label, "(") {
			// Extract function name and parameters
			// Label format from clangd/pylsp: " printf(const char *restrict format, ...)" or "print(values, sep, end, file, flush)"
			trimmedLabel := strings.TrimSpace(label)
			if parenIdx := strings.Index(trimmedLabel, "("); parenIdx > 0 {
				funcName := trimmedLabel[:parenIdx]
				params := trimmedLabel[parenIdx:]

				// Format: "funcName    (params) -> returnType" with column alignment
				padding := max(maxLabelLen-len(funcName)+2, 2)

				if item.Detail != "" && len(item.Detail) < 80 {
					label = funcName + strings.Repeat(" ", padding) + params + " -> " + item.Detail
				} else {
					label = funcName + strings.Repeat(" ", padding) + params
				}
			}
		} else if item.Detail != "" && len(item.Detail) < 80 {
			padding := maxLabelLen - len(item.Label) + 2
			label += strings.Repeat(" ", padding) + item.Detail
		}
		choices = append(choices, label)
	}

	stopSpinner()

	choice, _ := e.Menu(status, tty, "Completions", choices, e.Background, e.MenuTitleColor, e.MenuArrowColor, e.MenuTextColor, e.MenuHighlightColor, e.MenuSelectedColor, 0, false)
	if choice < 0 || choice >= len(items) {
		// the menu was canceled, so redraw the text that it covered
		const drawLines = true
		e.FullResetRedraw(c, status, drawLines, false)
		c.Draw()
		return false
	}

	undo.Snapshot(e)

	insertText := items[choice].InsertText
	if insertText == "" {
		insertText = items[choice].Label
	}
	if items[choice].TextEdit != nil && items[choice].TextEdit.NewText != "" {
		insertText = items[choice].TextEdit.NewText
	}

	// remove any existing parentheses from the insert text
	if parenIndex := strings.Index(insertText, "("); parenIndex > 0 {
		insertText = insertText[:parenIndex]
	}

	// some language servers return snippet syntax even when snippetSupport is false
	insertText = stripLSPSnippetPlaceholders(insertText)

	addParens := ""
	if (e.mode == mode.Brim || e.mode == mode.C || e.mode == mode.Cpp || e.mode == mode.Python) && strings.Contains(items[choice].Label, "(") {
		trimmedLabel := strings.TrimSpace(items[choice].Label)
		if startIdx := strings.Index(trimmedLabel, "("); startIdx >= 0 {
			if endIdx := strings.LastIndex(trimmedLabel, ")"); endIdx > startIdx {
				params := strings.TrimSpace(trimmedLabel[startIdx+1 : endIdx])
				if params == "" || params == "void" {
					addParens = "()"
				} else {
					addParens = "("
				}
			}
		}
	} else if items[choice].Detail != "" {
		detail := items[choice].Detail
		if strings.Contains(detail, "(") && strings.Contains(detail, ")") {
			startIdx := strings.Index(detail, "(")
			endIdx := strings.Index(detail, ")")
			if startIdx >= 0 && endIdx > startIdx {
				params := strings.TrimSpace(detail[startIdx+1 : endIdx])
				if params == "" || params == "&self" || params == "self" || params == "&mut self" || params == "mut self" || params == "self: *Self" || params == "self: Self" || params == "self: *const Self" {
					addParens = "()"
				} else {
					addParens = "("
				}
			}
		}
	}

	// fallback for functions/methods/constructors without parameter info
	if addParens == "" && (items[choice].Kind == lspKindMethod || items[choice].Kind == lspKindFunction || items[choice].Kind == lspKindConstructor) {
		addParens = "("
	}

	// clangd may return Kind=Text with a leading space in the Label for C/C++ functions
	// but not for variables like std::cout, so skip qualified names (lines containing ::)
	// and skip struct/union member access (lines where the prefix follows "." or "->")
	if addParens == "" && (e.mode == mode.Brim || e.mode == mode.C || e.mode == mode.Cpp) && items[choice].Kind <= lspKindText && strings.HasPrefix(items[choice].Label, " ") && !strings.Contains(currentLine, "::") && !isMemberAccess(currentLine) {
		addParens = "("
	}

	// Shell commands take arguments separated by spaces, not parentheses
	if e.mode == mode.Shell && addParens != "" {
		addParens = " "
	}

	// Haskell uses space-separated arguments, not parentheses
	if e.mode == mode.Haskell && addParens != "" {
		addParens = " "
	}

	// Nix applies functions by juxtaposition, and mostly completes attribute names
	if e.mode == mode.Nix {
		addParens = ""
	}

	// For C/C++, don't add parens for qualified completions (e.g. std::cout)
	// or struct/union member access (foo.bar, foo->bar), unless the Kind
	// explicitly indicates a callable
	if addParens != "" && (e.mode == mode.Brim || e.mode == mode.C || e.mode == mode.Cpp) && (strings.Contains(currentLine, "::") || isMemberAccess(currentLine)) {
		kind := items[choice].Kind
		if kind != lspKindMethod && kind != lspKindFunction && kind != lspKindConstructor {
			addParens = ""
		}
	}

	var charsToDelete int
	if items[choice].TextEdit != nil {
		rangeStart := items[choice].TextEdit.Range.Start.Character
		rangeEnd := items[choice].TextEdit.Range.End.Character
		charsToDelete = rangeEnd - rangeStart
	} else {
		// replace only the identifier, keeping any "pkgs." in front of it
		prefix, _, _ := completionPrefix(currentLine, e.mode)
		charsToDelete = len([]rune(prefix))
	}

	if charsToDelete > 0 {
		for i := 0; i < charsToDelete; i++ {
			e.Prev(c)
		}
		for i := 0; i < charsToDelete; i++ {
			e.Delete(c, false)
		}
	}

	// don't add "(" if the next char on the line is already "(",
	// e.g. when completing inside an existing call expression
	if addParens != "" {
		fullLine := e.Line(LineIndex(line))
		if x >= 0 && x < len([]rune(fullLine)) {
			nextRune := []rune(fullLine)[x]
			if nextRune == '(' {
				addParens = ""
			}
		}
	}

	e.InsertString(c, insertText+addParens)

	const drawLines = true
	e.FullResetRedraw(c, status, drawLines, false)
	e.redraw.Store(true)
	e.redrawCursor.Store(true)

	status.SetMessage("Completed: " + insertText)
	status.ShowNoTimeout(c, e)

	c.Draw()

	return true
}
