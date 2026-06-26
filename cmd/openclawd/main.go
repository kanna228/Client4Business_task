package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	composeFile     = "docker-compose.openclaw.yml"
	dataDir         = "docker-data"
	openclawHomeDir = "docker-data/openclaw"
	workspaceDir    = "docker-data/workspace"
	configPath      = "docker-data/openclaw/openclaw.json"
	projectName     = "client4business-openclaw"
)

type Env map[string]string

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) == 0 {
		printHelp()
		return nil
	}

	cmd := args[0]
	switch cmd {
	case "doctor":
		return doctor()
	case "init":
		return initDocker()
	case "up":
		if err := initDocker(); err != nil {
			return err
		}
		env, err := readEnv(".env")
		if err != nil {
			return err
		}
		if err := seedProviderAuth(env); err != nil {
			return err
		}
		if err := compose("up", "-d", "openclaw-gateway"); err != nil {
			return err
		}
		return waitAndStatus()
	case "down":
		return compose("down")
	case "restart":
		if err := compose("restart", "openclaw-gateway"); err != nil {
			return err
		}
		return waitAndStatus()
	case "reset-sessions":
		return resetSessions()
	case "status":
		return cli("channels", "status", "--probe")
	case "gateway":
		return cli("gateway", "status")
	case "test":
		msg := "Say exactly: CLOUD_OK"
		if len(args) > 1 {
			msg = strings.Join(args[1:], " ")
		}
		return cli("agent", "--agent", "main", "--session-key", fmt.Sprintf("go-smoke-%d", time.Now().Unix()), "--message", msg)
	case "logs":
		return compose("logs", "-f", "--tail=200", "openclaw-gateway")
	case "pairing":
		return pairing(args[1:])
	default:
		printHelp()
		return fmt.Errorf("unknown command %q", cmd)
	}
}

func printHelp() {
	fmt.Print(`OpenClaw Docker manager

Usage:
  go run ./cmd/openclawd -- doctor
  go run ./cmd/openclawd -- init
  go run ./cmd/openclawd -- up
  go run ./cmd/openclawd -- status
  go run ./cmd/openclawd -- test
  go run ./cmd/openclawd -- logs
  go run ./cmd/openclawd -- pairing list
  go run ./cmd/openclawd -- pairing approve CODE
  go run ./cmd/openclawd -- reset-sessions
  go run ./cmd/openclawd -- down
`)
}

func doctor() error {
	env, err := readEnv(".env")
	if err != nil {
		return err
	}

	fmt.Println("Workspace:", mustAbs("."))
	fmt.Println(".env:", present(".env"))
	fmt.Println(".gitignore contains .env:", gitignoreHasEnv())
	fmt.Println("Docker:", commandOK("docker", "version", "--format", "{{.Server.Version}}"))
	fmt.Println("Docker Compose:", commandOK("docker", "compose", "version"))
	fmt.Println("Go:", commandOK("go", "version"))

	for _, key := range []string{"AI_API_KEY", "GROQ_API_KEY", "TELEGRAM_BOT_TOKEN", "TELEGRAM_BOT_USERNAME"} {
		fmt.Printf("%s: %s\n", key, secretStatus(env[key]))
	}
	fmt.Printf("GEMINI_API_KEY: %s\n", secretStatus(env["GEMINI_API_KEY"]))

	provider, model, err := selectedProvider(env)
	if err != nil {
		fmt.Println("Selected model: not ok -", err)
	} else {
		fmt.Println("Selected provider:", provider)
		fmt.Println("Selected model:", model)
	}

	if key := env["GROQ_API_KEY"]; key != "" {
		ok, msg := groqSmoke(key)
		fmt.Println("Groq direct API:", statusLine(ok, msg))
	}
	if key := env["GEMINI_API_KEY"]; key != "" {
		ok, msg := geminiSmoke(key, strings.TrimPrefix(env["MODEL"], "google/"))
		fmt.Println("Google Gemini direct API:", statusLine(ok, msg))
	}
	if key := env["AI_API_KEY"]; key != "" {
		ok, msg := openAISmoke(key)
		fmt.Println("OpenAI direct API:", statusLine(ok, msg))
	}
	return nil
}

func initDocker() error {
	if err := ensureGatewayToken(".env"); err != nil {
		return err
	}

	env, err := readEnv(".env")
	if err != nil {
		return err
	}
	provider, model, err := selectedProvider(env)
	if err != nil {
		return err
	}
	if env["TELEGRAM_BOT_TOKEN"] == "" {
		return errors.New("TELEGRAM_BOT_TOKEN is missing in .env")
	}
	if env["OPENCLAW_GATEWAY_TOKEN"] == "" {
		return errors.New("OPENCLAW_GATEWAY_TOKEN could not be generated")
	}

	for _, p := range []string{openclawHomeDir, workspaceDir, filepath.Join(dataDir, "auth-profile-secrets")} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			return err
		}
	}
	if err := archiveBootstrapFile(); err != nil {
		return err
	}
	if err := writeCompose(); err != nil {
		return err
	}
	if err := writeOpenClawConfig(env); err != nil {
		return err
	}
	fmt.Println("Generated:", composeFile)
	fmt.Println("Generated:", configPath)
	fmt.Println("Provider:", provider)
	fmt.Println("Model:", model)
	fmt.Println("Gateway token: present")
	return nil
}

func ensureGatewayToken(path string) error {
	env, err := readEnv(path)
	if err != nil {
		return err
	}
	if strings.TrimSpace(env["OPENCLAW_GATEWAY_TOKEN"]) != "" {
		return nil
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteString("\nOPENCLAW_GATEWAY_TOKEN=" + token + "\n"); err != nil {
		return err
	}
	return nil
}

func pairing(args []string) error {
	if len(args) == 0 {
		return cli("pairing", "list", "telegram")
	}
	switch args[0] {
	case "list":
		return cli("pairing", "list", "telegram")
	case "approve":
		if len(args) < 2 {
			return errors.New("pairing approve requires CODE")
		}
		return cli("pairing", "approve", "telegram", args[1])
	default:
		return fmt.Errorf("unknown pairing command %q", args[0])
	}
}

func writeCompose() error {
	cwd := mustAbs(".")
	state := slash(filepath.Join(cwd, openclawHomeDir))
	workspace := slash(filepath.Join(cwd, workspaceDir))
	auth := slash(filepath.Join(cwd, dataDir, "auth-profile-secrets"))
	envFile := slash(filepath.Join(cwd, ".env"))

	text := fmt.Sprintf(`services:
  openclaw-gateway:
    image: ${OPENCLAW_IMAGE:-ghcr.io/openclaw/openclaw:latest}
    container_name: client4business-openclaw-gateway
    env_file:
      - path: %s
        required: true
    environment:
      HOME: /home/node
      OPENCLAW_HOME: /home/node
      OPENCLAW_STATE_DIR: /home/node/.openclaw
      OPENCLAW_CONFIG_PATH: /home/node/.openclaw/openclaw.json
      OPENCLAW_CONFIG_DIR: /home/node/.openclaw
      OPENCLAW_WORKSPACE_DIR: /home/node/.openclaw/workspace
      OPENCLAW_DISABLE_BONJOUR: "1"
      OPENAI_API_KEY: ${AI_API_KEY:-}
      GROQ_API_KEY: ${GROQ_API_KEY:-}
      GEMINI_API_KEY: ${GEMINI_API_KEY:-}
      GOOGLE_API_KEY: ${GEMINI_API_KEY:-}
      TZ: ${OPENCLAW_TZ:-UTC}
    volumes:
      - "%s:/home/node/.openclaw"
      - "%s:/home/node/.openclaw/workspace"
      - "%s:/home/node/.config/openclaw"
    ports:
      - "18789:18789"
      - "18790:18790"
    extra_hosts:
      - "host.docker.internal:host-gateway"
    cap_drop:
      - NET_RAW
      - NET_ADMIN
    security_opt:
      - no-new-privileges:true
    init: true
    restart: unless-stopped
    command: ["node", "dist/index.js", "gateway", "--bind", "lan", "--port", "18789"]
    healthcheck:
      test: ["CMD", "node", "-e", "fetch('http://127.0.0.1:18789/healthz').then((r)=>process.exit(r.ok?0:1)).catch(()=>process.exit(1))"]
      interval: 30s
      timeout: 5s
      retries: 5
      start_period: 20s

  openclaw-cli:
    image: ${OPENCLAW_IMAGE:-ghcr.io/openclaw/openclaw:latest}
    network_mode: "service:openclaw-gateway"
    env_file:
      - path: %s
        required: true
    environment:
      HOME: /home/node
      OPENCLAW_HOME: /home/node
      OPENCLAW_STATE_DIR: /home/node/.openclaw
      OPENCLAW_CONFIG_PATH: /home/node/.openclaw/openclaw.json
      OPENCLAW_CONFIG_DIR: /home/node/.openclaw
      OPENCLAW_WORKSPACE_DIR: /home/node/.openclaw/workspace
      OPENAI_API_KEY: ${AI_API_KEY:-}
      GROQ_API_KEY: ${GROQ_API_KEY:-}
      GEMINI_API_KEY: ${GEMINI_API_KEY:-}
      GOOGLE_API_KEY: ${GEMINI_API_KEY:-}
      BROWSER: echo
      TZ: ${OPENCLAW_TZ:-UTC}
    volumes:
      - "%s:/home/node/.openclaw"
      - "%s:/home/node/.openclaw/workspace"
      - "%s:/home/node/.config/openclaw"
    cap_drop:
      - NET_RAW
      - NET_ADMIN
    security_opt:
      - no-new-privileges:true
    init: true
    entrypoint: ["node", "dist/index.js"]
    depends_on:
      - openclaw-gateway
`, envFile, state, workspace, auth, envFile, state, workspace, auth)

	return os.WriteFile(composeFile, []byte(text), 0o600)
}

func writeOpenClawConfig(env Env) error {
	provider, model, err := selectedProvider(env)
	if err != nil {
		return err
	}
	profileID := provider + ":api-key"
	modelsConfig := providerModelsConfig(provider, model)

	cfg := map[string]any{
		"gateway": map[string]any{
			"mode": "local",
			"bind": "lan",
			"controlUi": map[string]any{
				"allowedOrigins": []string{"http://localhost:18789", "http://127.0.0.1:18789"},
			},
		},
		"auth": map[string]any{
			"order": map[string]any{
				provider: []string{profileID},
			},
		},
		"models": modelsConfig,
		"agents": map[string]any{
			"defaults": map[string]any{
				"model": map[string]any{
					"primary": model,
				},
				"contextTokens":          32768,
				"bootstrapMaxChars":      4096,
				"bootstrapTotalMaxChars": 12000,
				"startupContext": map[string]any{
					"enabled": false,
				},
				"compaction": map[string]any{
					"reserveTokensFloor": 20000,
					"reserveTokens":      20000,
					"keepRecentTokens":   300,
					"maxHistoryShare":    0.1,
				},
			},
		},
		"channels": map[string]any{
			"telegram": map[string]any{
				"enabled":  true,
				"botToken": env["TELEGRAM_BOT_TOKEN"],
				"dmPolicy": "open",
				"allowFrom": []string{"*"},
			},
		},
		"tools": map[string]any{
			"profile":    "minimal",
			"allow":      []string{},
			"alsoAllow":  []string{},
			"deny":       []string{"tool_search", "tool_describe", "web_fetch", "web_search", "skill_workshop"},
			"toolSearch": false,
			"web": map[string]any{
				"fetch":  map[string]any{"enabled": false},
				"search": map[string]any{"enabled": false},
			},
		},
	}

	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return os.WriteFile(configPath, raw, 0o600)
}

func archiveBootstrapFile() error {
	src := filepath.Join(workspaceDir, "BOOTSTRAP.md")
	if _, err := os.Stat(src); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	dstDir := filepath.Join(openclawHomeDir, "bootstrap-archive")
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		return err
	}
	dst := filepath.Join(dstDir, "BOOTSTRAP-"+time.Now().Format("20060102-150405")+".md")
	if err := os.Rename(src, dst); err != nil {
		return err
	}
	fmt.Println("Archived workspace BOOTSTRAP.md")
	return nil
}

func resetSessions() error {
	if err := compose("stop", "openclaw-gateway"); err != nil {
		return err
	}
	base := filepath.Join(openclawHomeDir, "agents", "main", "sessions")
	if _, err := os.Stat(base); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return compose("up", "-d", "openclaw-gateway")
		}
		return err
	}
	archive := filepath.Join(base, "backup-reset-"+time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(archive, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !(strings.HasSuffix(name, ".jsonl") || name == "sessions.json") {
			continue
		}
		if err := os.Rename(filepath.Join(base, name), filepath.Join(archive, name)); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(base, "sessions.json"), []byte("{}\n"), 0o600); err != nil {
		return err
	}
	fmt.Println("Archived OpenClaw sessions:", archive)
	return compose("up", "-d", "openclaw-gateway")
}

func providerModelsConfig(provider, model string) map[string]any {
	switch provider {
	case "google":
		id := strings.TrimPrefix(model, "google/")
		return map[string]any{
			"providers": map[string]any{
				"google": map[string]any{
					"api":           "google-generative-ai",
					"baseUrl":       "https://generativelanguage.googleapis.com/v1beta",
					"contextTokens": 32768,
					"maxTokens":     256,
					"models": []map[string]any{
						{
							"id":            id,
							"name":          "Google Gemini 2.5 Flash",
							"api":           "google-generative-ai",
							"contextWindow": 1048576,
							"contextTokens": 32768,
							"maxTokens":     256,
							"input":         []string{"text"},
						},
					},
				},
			},
		}
	case "groq":
		return map[string]any{
			"providers": map[string]any{
				"groq": map[string]any{
					"baseUrl":       "https://api.groq.com/openai/v1",
					"contextTokens": 32768,
					"maxTokens":     64,
					"models": []map[string]any{
						{
							"id":            "llama-3.1-8b-instant",
							"name":          "Groq Llama 3.1 8B Instant",
							"contextWindow": 32768,
							"maxTokens":     64,
							"input":         []string{"text"},
						},
					},
				},
			},
		}
	default:
		return map[string]any{}
	}
}

func compose(args ...string) error {
	full := append([]string{"compose", "-p", projectName, "-f", composeFile}, args...)
	return runCmd("docker", full...)
}

func seedProviderAuth(env Env) error {
	provider, _, err := selectedProvider(env)
	if err != nil {
		return err
	}
	key := providerAPIKey(env, provider)
	if key == "" {
		return fmt.Errorf("%s API key is missing in .env", provider)
	}
	fmt.Println("Auth profile:", provider, "writing")
	args := []string{
		"compose", "-p", projectName, "-f", composeFile,
		"run", "--rm", "--no-deps", "--entrypoint", "node", "openclaw-gateway",
		"dist/index.js", "models", "auth", "paste-api-key",
		"--provider", provider,
		"--profile-id", provider + ":api-key",
	}
	return runCmdInput(key+"\n", "docker", args...)
}

func cli(args ...string) error {
	full := append([]string{"compose", "-p", projectName, "-f", composeFile, "run", "--rm", "openclaw-cli"}, args...)
	return runCmd("docker", full...)
}

func runCmd(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	cmd.Env = os.Environ()
	return cmd.Run()
}

func runCmdInput(input string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = strings.NewReader(input)
	cmd.Env = os.Environ()
	return cmd.Run()
}

func waitAndStatus() error {
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		if healthy() {
			return cli("channels", "status", "--probe")
		}
		time.Sleep(3 * time.Second)
	}
	return cli("gateway", "status")
}

func healthy() bool {
	cmd := exec.Command("docker", "inspect", "-f", "{{.State.Health.Status}}", "client4business-openclaw-gateway")
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) == "healthy"
}

func readEnv(path string) (Env, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()

	env := Env{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || !strings.Contains(line, "=") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		env[strings.TrimSpace(parts[0])] = strings.Trim(strings.TrimSpace(parts[1]), `"'`)
	}
	return env, sc.Err()
}

func groqSmoke(key string) (bool, string) {
	body := map[string]any{
		"model": "llama-3.1-8b-instant",
		"messages": []map[string]string{
			{"role": "user", "content": "Say exactly: GROQ_OK"},
		},
		"max_tokens":  32,
		"temperature": 0,
	}
	status, text := postJSON("https://api.groq.com/openai/v1/chat/completions", key, body)
	if status >= 200 && status < 300 && strings.Contains(text, "GROQ_OK") {
		return true, "ok"
	}
	return false, summarizeAPIError(status, text)
}

func openAISmoke(key string) (bool, string) {
	body := map[string]any{
		"model":             "gpt-4.1-mini",
		"input":             "Say exactly: OPENAI_OK",
		"max_output_tokens": 16,
	}
	status, text := postJSON("https://api.openai.com/v1/responses", key, body)
	if status >= 200 && status < 300 && strings.Contains(text, "OPENAI_OK") {
		return true, "ok"
	}
	return false, summarizeAPIError(status, text)
}

func geminiSmoke(key, model string) (bool, string) {
	if model == "" {
		model = "gemini-2.5-flash"
	}
	body := map[string]any{
		"contents": []map[string]any{
			{
				"parts": []map[string]string{
					{"text": "Say exactly: GEMINI_OK"},
				},
			},
		},
		"generationConfig": map[string]any{
			"temperature":     0,
			"maxOutputTokens": 32,
		},
	}
	status, text := postJSON("https://generativelanguage.googleapis.com/v1beta/models/"+model+":generateContent?key="+key, "", body)
	if status >= 200 && status < 300 && strings.Contains(text, "GEMINI_OK") {
		return true, "ok"
	}
	return false, summarizeAPIError(status, text)
}

func postJSON(url, key string, body any) (int, string) {
	raw, _ := json.Marshal(body)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return 0, err.Error()
	}
	req.Header.Set("Authorization", "Bearer "+key)
	if key == "" {
		req.Header.Del("Authorization")
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	return res.StatusCode, string(data)
}

func selectedProvider(env Env) (string, string, error) {
	provider := strings.ToLower(strings.TrimSpace(env["AI_PROVIDER"]))
	model := strings.TrimSpace(env["MODEL"])
	if model == "" {
		model = "google/gemini-2.5-flash"
	}
	if provider == "" {
		switch {
		case strings.HasPrefix(model, "google/"):
			provider = "google"
		case strings.HasPrefix(model, "groq/"):
			provider = "groq"
		case strings.HasPrefix(model, "openai/"):
			provider = "openai"
		}
	}
	switch provider {
	case "google", "gemini":
		provider = "google"
		if !strings.HasPrefix(model, "google/") {
			model = "google/" + strings.TrimPrefix(model, "gemini/")
		}
	case "groq":
		if !strings.HasPrefix(model, "groq/") {
			model = "groq/" + model
		}
	case "openai":
		if !strings.HasPrefix(model, "openai/") {
			model = "openai/" + model
		}
	default:
		return "", "", fmt.Errorf("unsupported AI_PROVIDER %q", env["AI_PROVIDER"])
	}
	return provider, model, nil
}

func providerAPIKey(env Env, provider string) string {
	switch provider {
	case "google":
		if env["GEMINI_API_KEY"] != "" {
			return env["GEMINI_API_KEY"]
		}
		return env["GOOGLE_API_KEY"]
	case "groq":
		return env["GROQ_API_KEY"]
	case "openai":
		return env["AI_API_KEY"]
	default:
		return ""
	}
}

func summarizeAPIError(status int, raw string) string {
	var parsed struct {
		Error struct {
			Message string `json:"message"`
			Code    string `json:"code"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(raw), &parsed) == nil && parsed.Error.Message != "" {
		if parsed.Error.Code != "" {
			return fmt.Sprintf("HTTP %d %s: %s", status, parsed.Error.Code, parsed.Error.Message)
		}
		return fmt.Sprintf("HTTP %d: %s", status, parsed.Error.Message)
	}
	if len(raw) > 240 {
		raw = raw[:240] + "..."
	}
	return fmt.Sprintf("HTTP %d: %s", status, strings.TrimSpace(raw))
}

func commandOK(name string, args ...string) string {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "not ok"
	}
	return strings.TrimSpace(string(out))
}

func present(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func gitignoreHasEnv() bool {
	data, err := os.ReadFile(".gitignore")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == ".env" {
			return true
		}
	}
	return false
}

func secretStatus(value string) string {
	if value == "" {
		return "missing"
	}
	return fmt.Sprintf("present (%d chars)", len(value))
}

func statusLine(ok bool, msg string) string {
	if ok {
		return "ok"
	}
	return "not ok - " + msg
}

func mustAbs(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}

func slash(path string) string {
	if runtime.GOOS == "windows" {
		return filepath.ToSlash(path)
	}
	return path
}
