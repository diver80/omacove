package omacove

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
	"path/filepath"
	"strings"
	"time"
)

// AIEngine handles Prompt 1 (Create 1..N panels) and Prompt 2 (Refine existing panel)
// across Gemini (Antigravity Login or API Key) and Claude (API Key, Antigravity or CLI).
type AIEngine struct {
	Config     *Config
	Vault      *Vault
	Jira       *JiraModuleState // its instances' credentials are offered to panels too
	HTTPClient *http.Client
}

// NewAIEngine creates an AIEngine bound to cfg.
func NewAIEngine(cfg *Config) *AIEngine {
	return &AIEngine{
		Config: cfg,
		HTTPClient: &http.Client{
			Timeout: 150 * time.Second,
		},
	}
}

// ActiveProviderSummary returns a human-readable badge string for the currently selected provider/auth mode.
func (e *AIEngine) ActiveProviderSummary() string {
	cfg := e.Config
	if cfg.ActiveProvider == ProviderClaude {
		switch cfg.ClaudeAuthMode {
		case ClaudeAuthAntigravity:
			return fmt.Sprintf("Claude (%s via Antigravity OAuth)", cfg.ClaudeModel)
		case ClaudeAuthCLI:
			return fmt.Sprintf("Claude (%s via claude CLI)", cfg.ClaudeModel)
		default:
			if isClaudeOAuthToken(cfg.ClaudeAPIKey) {
				return fmt.Sprintf("Claude (%s via claude CLI + setup-token)", cfg.ClaudeModel)
			}
			return fmt.Sprintf("Claude (%s via Anthropic API Key)", cfg.ClaudeModel)
		}
	}
	if cfg.GeminiAuthMode == GeminiAuthAntigravity {
		return fmt.Sprintf("Gemini (%s via Antigravity Login)", cfg.GeminiModel)
	}
	return fmt.Sprintf("Gemini (%s via Gemini API Key)", cfg.GeminiModel)
}

// TestConnection verifies the active AI provider and returns a short status message + latency.
func (e *AIEngine) TestConnection(ctx context.Context) (string, error) {
	start := time.Now()
	resp, providerUsed, err := e.Complete(ctx, "Reply with the exact string: OMACOVE_AI_OK")
	elapsed := time.Since(start).Round(time.Millisecond)
	if err != nil {
		return "", err
	}
	snippet := strings.TrimSpace(resp)
	if len(snippet) > 80 {
		snippet = snippet[:80] + "..."
	}
	return fmt.Sprintf("Connected via %s (%s): %s", providerUsed, elapsed, snippet), nil
}

// Complete sends a prompt to the active LLM provider (Gemini or Claude) and returns the raw text response.
func (e *AIEngine) Complete(ctx context.Context, prompt string) (string, string, error) {
	return e.CompleteRequest(ctx, prompt, nil)
}

// CompleteRequest sends a prompt with attached images to the active provider,
// reports the run to the context's AIProgress and returns the answer and the provider used.
func (e *AIEngine) CompleteRequest(ctx context.Context, prompt string, images []AIImage) (string, string, error) {
	start := time.Now()
	if len(images) > 0 {
		progressStep(ctx, T("Anfrage an %s gesendet (%d Zeichen, %d Bild(er))"), e.ActiveProviderSummary(), len(prompt), len(images))
	} else {
		progressStep(ctx, T("Anfrage an %s gesendet (%d Zeichen)"), e.ActiveProviderSummary(), len(prompt))
	}
	out, label, err := e.complete(ctx, prompt, images)
	if err == nil {
		progressStep(ctx, T("Antwort erhalten nach %d s (%d Zeichen)"), int(time.Since(start).Seconds()), len(out))
		logf("ai", "%s answered in %.1f s (%d characters asked, %d images, %d answered)", label, time.Since(start).Seconds(), len(prompt), len(images), len(out))
	} else {
		logf("ai", "%s failed after %.1f s: %v", label, time.Since(start).Seconds(), err)
	}
	return out, label, err
}

func (e *AIEngine) complete(ctx context.Context, prompt string, images []AIImage) (string, string, error) {
	cfg := e.Config
	if cfg.ActiveProvider == ProviderClaude {
		switch cfg.ClaudeAuthMode {
		case ClaudeAuthAntigravity:
			model := cfg.ClaudeModel
			if model == "" {
				model = "claude-sonnet-5-5-medium"
			}
			out, err := e.runAntigravityCLI(ctx, model, prompt, images)
			return out, "Claude/Antigravity (" + model + ")", err
		case ClaudeAuthCLI:
			out, err := e.runClaudeCLI(ctx, prompt, images)
			return out, "Claude CLI", err
		default:
			if strings.TrimSpace(cfg.ClaudeAPIKey) == "" {
				// Auto-fallback to Antigravity if available
				if st := InspectAntigravityAuth(cfg); st.Available {
					model := cfg.ClaudeModel
					if !strings.Contains(model, "5-5") {
						model = "claude-sonnet-5-5-medium"
					}
					out, err := e.runAntigravityCLI(ctx, model, prompt, images)
					return out, "Claude/Antigravity Fallback (" + model + ")", err
				}
				if isMobile() {
					return "", "", errors.New(T("Kein Anthropic-API-Key eingetragen. Auf dem Handy geht Claude nur mit einem API-Key von console.anthropic.com."))
				}
				return "", "", errors.New("Anthropic API Key is empty (configure in Settings or switch Claude Auth Mode to Antigravity)")
			}
			if isClaudeOAuthToken(cfg.ClaudeAPIKey) && isMobile() {
				return "", "", errors.New(T("Ein Token aus „claude setup-token“ braucht die claude CLI, die es auf dem Handy nicht gibt. Bitte einen API-Key von console.anthropic.com eintragen."))
			}
			if isClaudeOAuthToken(cfg.ClaudeAPIKey) {
				// A "claude setup-token" token is not an API key: the API rejects it
				// as x-api-key. The claude CLI accepts it via CLAUDE_CODE_OAUTH_TOKEN.
				out, err := e.runClaudeCLI(ctx, prompt, images)
				return out, "Claude CLI (setup-token)", err
			}
			out, err := e.callAnthropicAPI(ctx, cfg.ClaudeAPIKey, cfg.ClaudeModel, prompt, images)
			return out, "Claude API (" + cfg.ClaudeModel + ")", err
		}
	}

	// Default: Gemini
	if cfg.GeminiAuthMode == GeminiAuthAntigravity {
		st := InspectAntigravityAuth(cfg)
		if st.Available {
			out, err := e.runAntigravityCLI(ctx, cfg.GeminiModel, prompt, images)
			if err == nil {
				return out, "Gemini/Antigravity (" + cfg.GeminiModel + ")", nil
			}
			// If API key is also configured, try it as backup
			if strings.TrimSpace(cfg.GeminiAPIKey) != "" {
				out2, err2 := e.callGeminiAPI(ctx, cfg.GeminiAPIKey, cfg.GeminiModel, prompt, images)
				if err2 == nil {
					return out2, "Gemini API Key Fallback", nil
				}
			}
			return "", "", err
		}
		if strings.TrimSpace(cfg.GeminiAPIKey) != "" {
			out, err := e.callGeminiAPI(ctx, cfg.GeminiAPIKey, cfg.GeminiModel, prompt, images)
			return out, "Gemini API Key", err
		}
		return "", "", errors.New("Antigravity login not active and no Gemini API Key set – click 'Antigravity Login' or enter an API Key in Settings")
	}

	if strings.TrimSpace(cfg.GeminiAPIKey) == "" {
		if isMobile() {
			return "", "", errors.New(T("Kein Gemini-API-Key eingetragen. Auf dem Handy geht Gemini nur mit API-Key: in den Einstellungen eintragen, kostenlos unter aistudio.google.com/apikey."))
		}
		if st := InspectAntigravityAuth(cfg); st.Available {
			out, err := e.runAntigravityCLI(ctx, cfg.GeminiModel, prompt, images)
			return out, "Gemini/Antigravity (" + cfg.GeminiModel + ")", err
		}
		return "", "", errors.New("Gemini API Key is empty (enter key in Settings or switch to Antigravity Login)")
	}
	out, err := e.callGeminiAPI(ctx, cfg.GeminiAPIKey, cfg.GeminiModel, prompt, images)
	return out, "Gemini API (" + cfg.GeminiModel + ")", err
}

func (e *AIEngine) runAntigravityCLI(ctx context.Context, model, prompt string, images []AIImage) (string, error) {
	st := InspectAntigravityAuth(e.Config)
	bin := st.CLIPath
	if bin == "" {
		bin = "agy"
	}
	// agy takes images as files: allow their folders and name them in the prompt.
	var extra []string
	if len(images) > 0 {
		dirs := map[string]bool{}
		var paths []string
		for _, img := range images {
			if d := filepath.Dir(img.Path); !dirs[d] {
				dirs[d] = true
				extra = append(extra, "--add-dir", d)
			}
			paths = append(paths, img.Path)
		}
		prompt += "\n\nAttached image files (open and look at each one before answering):\n" + strings.Join(paths, "\n")
	}
	args := append(extra, antigravityArgs(model, prompt)...)
	return runCLI(ctx, "agy CLI", bin, args, nil, nil, func(line string) { progressOutput(ctx, line+"\n") })
}

// cliTimeout bounds one CLI call; generating a multi-panel JSON answer can take a while.
var cliTimeout = 150 * time.Second

// antigravityArgs builds the agy command line. -p (--print) takes the prompt as
// its value, so it goes last: "-p --disable-slash-commands <prompt>" sent the
// flag as the prompt (agy 1.5 rejects that).
func antigravityArgs(model, prompt string) []string {
	args := []string{"--disable-slash-commands"}
	if model != "" {
		args = append(args, "--model", model)
	}
	return append(args, "-p", prompt)
}

// credentialCatalog is the catalog of the variables' names (never values) for the AI prompt.
func (e *AIEngine) credentialCatalog() string {
	return credentialCatalogText(e.Vault, e.Jira)
}

// PanelEnv is the environment panel commands get: Jira instances, then the vault.
func (a *App) PanelEnv() []string { return panelEnv(a.Vault, a.Jira) }

// panelEnv is the environment added to every panel command and action.
func panelEnv(v *Vault, j *JiraModuleState) []string {
	env := append(j.CredentialEnv(), v.EnvSlice()...) // later duplicates win: the vault overrides
	setLogSecrets(env)                                // the log and the run list show these values as $NAME
	return env
}

// credentialCatalogText lists the variable names and descriptions for the AI.
func credentialCatalogText(v *Vault, j *JiraModuleState) string {
	var b strings.Builder
	if v != nil && v.AIPromptCatalog() != "None configured." {
		b.WriteString(v.AIPromptCatalog())
	}
	for _, m := range j.CredentialCatalog() {
		if v != nil && v.Get(m.Name) != "" {
			continue // the vault's entry of that name is used
		}
		b.WriteString(fmt.Sprintf("- $%s : %s\n", m.Name, m.Description))
	}
	if b.Len() == 0 {
		return "None configured."
	}
	return b.String()
}

// unreachableErr says which AI failed, naming the configured one when the call did not get that far.
func (e *AIEngine) unreachableErr(providerLabel string, err error) error {
	if providerLabel == "" {
		providerLabel = e.ActiveProviderSummary()
	}
	if IsQuotaError(err) {
		return fmt.Errorf("%w (%s): %v", ErrQuotaExceeded, providerLabel, err)
	}
	return fmt.Errorf(T("KI nicht erreichbar (%s): %w"), providerLabel, err)
}

func (e *AIEngine) runClaudeCLI(ctx context.Context, prompt string, images []AIImage) (string, error) {
	bin := e.Config.ClaudeCLIPath
	if bin == "" {
		bin = "claude"
	}
	var env []string
	if tok := strings.TrimSpace(e.Config.ClaudeAPIKey); isClaudeOAuthToken(tok) {
		env = []string{"CLAUDE_CODE_OAUTH_TOKEN=" + tok}
	}
	// stream-json both ways: images go in as content blocks, text comes back as it is written.
	col := &claudeStreamCollector{ctx: ctx}
	if _, err := runCLI(ctx, "claude CLI", bin, claudeCLIArgs(e.Config.ClaudeModel), env, claudeStreamInput(prompt, images), col.line); err != nil {
		return "", err
	}
	out, err := col.answer()
	if err != nil {
		return "", fmt.Errorf("claude CLI: %w", err)
	}
	return out, nil
}

// anthropicModelID turns the Antigravity-style name ("claude-sonnet-5-5-medium")
// into an API model ID ("claude-sonnet-5-5").
func anthropicModelID(model string) string {
	m := strings.TrimSpace(model)
	if m == "" {
		return "claude-sonnet-5-5"
	}
	for _, eff := range []string{"-low", "-medium", "-high"} {
		m = strings.TrimSuffix(m, eff)
	}
	return m
}

// isClaudeOAuthToken reports whether key is a long-lived token from "claude setup-token"
// rather than an Anthropic API key (sk-ant-api…).
func isClaudeOAuthToken(key string) bool {
	return strings.HasPrefix(strings.TrimSpace(key), "sk-ant-oat")
}

// claudeCLIArgs builds a plain text-in/text-out claude call: no tools, MCP servers,
// skills or saved session — the full agent setup made one call take longer than the timeout.
// The configured model uses Antigravity names ("claude-sonnet-5-5-medium"), so it is
// mapped to the CLI's family alias plus effort level.
func claudeCLIArgs(model string) []string {
	args := []string{"--tools", "", "--strict-mcp-config", "--disable-slash-commands", "--no-session-persistence"}
	m := strings.ToLower(model)
	for _, fam := range []string{"fable", "opus", "sonnet", "haiku"} {
		if strings.Contains(m, fam) {
			args = append(args, "--model", fam)
			break
		}
	}
	for _, eff := range []string{"low", "medium", "high"} {
		if strings.HasSuffix(m, "-"+eff) {
			args = append(args, "--effort", eff)
			break
		}
	}
	return append(args, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--include-partial-messages")
}

// ErrQuotaExceeded wraps AI errors caused by exhausted credits or rate/quota limits.
var ErrQuotaExceeded = errors.New("quota exceeded")

// IsQuotaError reports whether err indicates exhausted credits, quota, or a 429 limit.
func IsQuotaError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrQuotaExceeded) {
		return true
	}
	s := strings.ToLower(err.Error())
	for _, pat := range []string{
		"resource_exhausted",
		"credits balance is too low",
		"insufficient_quota",
		"quota exceeded",
		"rate limit",
		"status 429",
		"http 429",
		"429)",
	} {
		if strings.Contains(s, pat) {
			return true
		}
	}
	return false
}

// claudeCLIBin returns the path to a working claude binary, or "" if unavailable.
func claudeCLIBin(cfg *Config) string {
	if cfg != nil {
		if b := executableFile(cfg.ClaudeCLIPath); b != "" {
			return b
		}
	}
	if b, err := exec.LookPath("claude"); err == nil && b != "" {
		return b
	}
	for _, cand := range []string{"/opt/homebrew/bin/claude", "/usr/local/bin/claude", homePath(".local", "bin", "claude")} {
		if b := executableFile(cand); b != "" {
			return b
		}
	}
	return ""
}

// CanFallbackToClaudeCLI reports whether switching to Claude CLI is possible and not already active.
func CanFallbackToClaudeCLI(cfg *Config) bool {
	if cfg == nil {
		return false
	}
	if cfg.ActiveProvider == ProviderClaude && cfg.ClaudeAuthMode == ClaudeAuthCLI {
		return false
	}
	return claudeCLIBin(cfg) != ""
}

// friendlyAIError turns raw quota/429 responses into a clear hint for the UI while keeping short context.
func friendlyAIError(err error) string {
	if err == nil {
		return ""
	}
	if IsQuotaError(err) {
		return T("Antigravity-/API-Guthaben aufgebraucht (429). Wechsle auf Claude CLI oder einen anderen API-Key.")
	}
	return err.Error()
}

// cliErrorDetail returns the most useful part of a failed CLI's output for the error message.
func cliErrorDetail(stdout, stderr string) string {
	var lines []string
	for _, l := range strings.Split(stderr, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "Warning: this sign-in can end") {
			continue
		}
		lines = append(lines, l)
	}
	msg := strings.Join(lines, " ")
	if msg == "" {
		msg = strings.TrimSpace(stdout)
	}
	if msg == "" {
		return T("keine Ausgabe")
	}
	return truncateStr(strings.Join(strings.Fields(msg), " "), 200)
}

func (e *AIEngine) callGeminiAPI(ctx context.Context, apiKey, model, prompt string, images []AIImage) (string, error) {
	apiModel := model
	if apiModel == "" || strings.HasPrefix(apiModel, "gemini-4-") || strings.HasPrefix(apiModel, "gemini-3.8-") {
		apiModel = "gemini-2.5-flash"
	}
	url := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent", apiModel)

	parts := []map[string]any{{"text": prompt}}
	for _, img := range images {
		parts = append(parts, map[string]any{"inline_data": map[string]any{"mime_type": img.MediaType, "data": img.base64()}})
	}
	payload := map[string]any{
		"contents": []map[string]any{{"parts": parts}},
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", apiKey) // never in the URL: transport errors print the URL

	resp, err := e.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("Gemini API HTTP %d: %s", resp.StatusCode, string(raw))
	}

	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Candidates) == 0 || len(parsed.Candidates[0].Content.Parts) == 0 {
		return "", errors.New("Gemini API returned empty candidates")
	}
	progressOutput(ctx, parsed.Candidates[0].Content.Parts[0].Text)
	return parsed.Candidates[0].Content.Parts[0].Text, nil
}

func (e *AIEngine) callAnthropicAPI(ctx context.Context, apiKey, model, prompt string, images []AIImage) (string, error) {
	apiModel := anthropicModelID(model)
	content := []map[string]any{{"type": "text", "text": prompt}}
	for _, img := range images {
		content = append(content, map[string]any{
			"type":   "image",
			"source": map[string]any{"type": "base64", "media_type": img.MediaType, "data": img.base64()},
		})
	}
	payload := map[string]any{
		"model":      apiModel,
		"max_tokens": 8192,
		"messages": []map[string]any{
			{"role": "user", "content": content},
		},
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.anthropic.com/v1/messages", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("anthropic-version", "2023-06-01")

	resp, err := e.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("Anthropic API HTTP %d: %s", resp.StatusCode, string(raw))
	}

	var parsed struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Content) == 0 {
		return "", errors.New("Anthropic API returned empty content")
	}
	progressOutput(ctx, parsed.Content[0].Text)
	return parsed.Content[0].Text, nil
}

// GenerateWidget is Prompt 1: the AI writes one JSX widget for the request. OmaCove checks
// it (compile, one run, one render) and gives the AI one round to fix what failed.
func (e *AIEngine) GenerateWidget(ctx context.Context, userPrompt string, images ...AIImage) (*PanelSpec, *widgetCheck, string, error) {
	catalog := e.credentialCatalog()
	exampleName := "system"
	platformNote := "Use only commands that exist on a standard macOS (curl, awk, sed, python3, osascript, …) unless the request names a tool."
	if isMobile() {
		exampleName = "weather"
		platformNote = "This widget runs on a mobile device (Android/iOS) where NO shell commands, CLI tools, curl or run() exist. Always use export const command = (dispatch) => fetch(url)... (or timers in init(dispatch) with no command) and dispatch({ type: \"UB/COMMAND_RAN\", output, error })."
	}
	prompt := fmt.Sprintf(`You write ONE OmaCove desktop widget for this request:

REQUEST: %q

%s
## A complete widget that ships with OmaCove

`+"```jsx"+`
%s
`+"```"+`

## Variables (OmaCove sets them for the command; use $NAME, never a value, and list every one the widget uses in meta.vault, e.g. meta = { …, vault: ["NAME"] } – it gets no other)

%s

Answer with the complete widget file in ONE `+"```jsx"+` block and nothing else. Start the file
with a comment line "// Title: what it shows". Export meta with title and icon, a menubar
text and a status. %s`, userPrompt, widgetGuide(), TemplateSource(exampleName), catalog, platformNote)
	prompt += timeZoneNote + languageNote() + imagePromptNote(len(images))
	src, chk, label, err := e.writeWidget(ctx, prompt, images)
	if err != nil {
		return nil, chk, label, err
	}
	p := &PanelSpec{Type: PanelTypeJSX, Source: src, Kind: "widget", Enabled: true}
	applyCheckMeta(p, chk)
	if p.Title == "" {
		p.Title = truncateStr(userPrompt, 40)
	}
	p.ID = Slugify(p.Title)
	p.Normalize()
	p.PromptHistory = []PromptStep{{
		Step: 1, Prompt: userPrompt, Provider: string(e.Config.ActiveProvider), Model: label,
		Timestamp: time.Now().Format("15:04:05"), Snapshot: p.Snapshot(),
	}}
	return p, chk, label, nil
}

// RefineWidget is Prompt 2 (3, …): the AI changes a widget's file as asked, checked as above.
func (e *AIEngine) RefineWidget(ctx context.Context, existing *PanelSpec, refinePrompt string, images ...AIImage) (*PanelSpec, *widgetCheck, string, error) {
	if existing.Type != PanelTypeJSX {
		return nil, nil, "", errors.New(T("nur Widgets lassen sich mit der KI ändern"))
	}
	catalog := e.credentialCatalog()
	prompt := fmt.Sprintf(`You change an OmaCove desktop widget. This is its file, %s.jsx:

`+"```jsx"+`
%s
`+"```"+`

CHANGE: %q

%s
## Variables (OmaCove sets them for the command; use $NAME, never a value, and list every one the widget uses in meta.vault, e.g. meta = { …, vault: ["NAME"] } – it gets no other)

%s

Answer with the complete changed file in ONE `+"```jsx"+` block and nothing else. Keep what the
change doesn't touch as it is.`, existing.ID, existing.Source, refinePrompt, widgetGuide(), catalog)
	if isMobile() {
		prompt += "\n\nThis widget runs on a mobile device (Android/iOS): do NOT use shell commands or run(); use fetch(url) inside command = (dispatch) => ... or timers in init(dispatch)."
	}
	prompt += timeZoneNote + languageNote() + imagePromptNote(len(images))
	src, chk, label, err := e.writeWidget(ctx, prompt, images)
	if err != nil {
		return nil, chk, label, err
	}
	updated := *existing
	updated.Source = src
	updated.LastRunError = ""
	applyCheckMeta(&updated, chk)
	hist := append([]PromptStep(nil), existing.PromptHistory...)
	if len(hist) > 0 && hist[len(hist)-1].Snapshot == nil {
		hist[len(hist)-1].Snapshot = existing.Snapshot()
	}
	updated.PromptHistory = append(hist, PromptStep{
		Step: len(existing.PromptHistory) + 1, Prompt: refinePrompt, Provider: string(e.Config.ActiveProvider),
		Model: label, Timestamp: time.Now().Format("15:04:05"), Snapshot: updated.Snapshot(),
	})
	return &updated, chk, label, nil
}

// applyCheckMeta takes the widget's meta into p, unless the user renamed it.
func applyCheckMeta(p *PanelSpec, chk *widgetCheck) {
	if chk == nil {
		return
	}
	m := chk.Meta
	if !p.Renamed {
		if m.Title != "" {
			p.Title = m.Title
		}
		if m.Icon != "" {
			p.Icon = m.Icon
		}
	}
	if m.Subtitle != "" {
		p.Subtitle = m.Subtitle
	}
	if m.Size != "" && p.DashboardSize == "" {
		p.DashboardSize = m.Size
	}
	if chk.MenuBar != "" {
		p.BadgeText = chk.MenuBar
	}
	if chk.Status != "" {
		p.Status = chk.Status
	}
}

// widgetRepairRounds is how often the AI may fix a widget that failed its check.
const widgetRepairRounds = 2

// writeWidget asks the AI for a widget file and checks it; a failed check goes back to
// the AI with the error. A widget that loads but whose command fails is kept (the
// network or a tool may be missing here): the check says so.
func (e *AIEngine) writeWidget(ctx context.Context, prompt string, images []AIImage) (string, *widgetCheck, string, error) {
	raw, label, err := e.CompleteRequest(ctx, prompt, images)
	if err != nil {
		return "", nil, label, e.unreachableErr(label, err)
	}
	dir := e.Config.PanelsDir
	_ = os.MkdirAll(dir, 0o755)
	var src string
	var chk *widgetCheck
	for round := 0; ; round++ {
		src = extractJSX(raw)
		if src == "" {
			chk = &widgetCheck{Err: errors.New("the answer holds no ```jsx block")}
		} else {
			progressStep(ctx, "%s", T("Prüfe das Widget (kompilieren, Befehl, Darstellung) …"))
			// dry: the AI's code runs nothing (no command, no run(), no fetch, no vault)
			// before the user has seen and allowed it
			chk = dryCheckWidget(ctx, dir, "new-widget", src)
		}
		if chk.OK() || round >= widgetRepairRounds || ctx.Err() != nil {
			break
		}
		if chk.Err == nil && round > 0 {
			break // only the command fails, after a fix already: keep it
		}
		progressStep(ctx, T("Das Widget hat einen Fehler – die KI korrigiert ihn (%d/%d) …"), round+1, widgetRepairRounds)
		logf("ai", "widget from %s failed its check: %s", label, truncateStr(chk.Problem(), 300))
		fix := fmt.Sprintf(`The widget you wrote fails OmaCove's check:

%s

This is the file:

`+"```jsx"+`
%s
`+"```"+`

Fix it. Answer with the complete corrected file in ONE `+"```jsx"+` block and nothing else.`, truncateStr(chk.Problem(), 2000), truncateStr(src, 30000))
		raw, _, err = e.CompleteRequest(ctx, fix, nil)
		if err != nil {
			break
		}
	}
	if src == "" || chk.Err != nil {
		problem := "?"
		if chk != nil {
			problem = chk.Problem()
		}
		return "", chk, label, fmt.Errorf(T("die KI hat kein funktionierendes Widget geschrieben (%s): %s"), label, truncateStr(problem, 240))
	}
	return strings.TrimSpace(src) + "\n", chk, label, nil
}

// extractJSX takes the widget file out of an AI answer: the first ```jsx (or js, tsx, …)
// block, else the whole answer when it looks like a module.
func extractJSX(raw string) string {
	t := strings.TrimSpace(raw)
	if i := strings.Index(t, "```"); i >= 0 {
		rest := t[i+3:]
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			lang := strings.ToLower(strings.TrimSpace(rest[:nl]))
			switch lang {
			case "", "jsx", "js", "javascript", "tsx", "ts", "typescript", "react":
				body := rest[nl+1:]
				if end := strings.Index(body, "```"); end >= 0 {
					body = body[:end]
				}
				return strings.TrimSpace(body)
			}
		}
	}
	if strings.Contains(t, "export ") {
		return t
	}
	return ""
}

func extractPanelsFromText(raw string) ([]*PanelSpec, error) {
	trimmed := strings.TrimSpace(raw)
	if idx := strings.Index(trimmed, "```json"); idx >= 0 {
		trimmed = trimmed[idx+7:]
		if end := strings.Index(trimmed, "```"); end >= 0 {
			trimmed = trimmed[:end]
		}
	} else if idx := strings.Index(trimmed, "```"); idx >= 0 {
		trimmed = trimmed[idx+3:]
		if end := strings.Index(trimmed, "```"); end >= 0 {
			trimmed = trimmed[:end]
		}
	}
	trimmed = strings.TrimSpace(trimmed)

	// Try array first
	if start := strings.Index(trimmed, "["); start >= 0 {
		if end := strings.LastIndex(trimmed, "]"); end > start {
			candidate := trimmed[start : end+1]
			var arr []*PanelSpec
			if err := json.Unmarshal([]byte(candidate), &arr); err == nil && len(arr) > 0 {
				return arr, nil
			}
		}
	}
	// Try single object
	if start := strings.Index(trimmed, "{"); start >= 0 {
		if end := strings.LastIndex(trimmed, "}"); end > start {
			candidate := trimmed[start : end+1]
			var single PanelSpec
			if err := json.Unmarshal([]byte(candidate), &single); err == nil && single.Title != "" {
				return []*PanelSpec{&single}, nil
			}
		}
	}
	return nil, errors.New("could not parse PanelSpec JSON from response")
}

func synthesizeHTMLForPanel(p *PanelSpec) string {
	accent := "#7aa2f7"
	switch p.Status {
	case "crit":
		accent = "#f7768e"
	case "warn":
		accent = "#e0af68"
	case "ok":
		accent = "#9ece6a"
	}
	var rowsHTML strings.Builder
	for _, r := range p.Rows {
		rowsHTML.WriteString(fmt.Sprintf(`<div class="row"><span>%s</span><strong>%s</strong></div>`, r.Left, r.Right))
	}
	return fmt.Sprintf(`<!DOCTYPE html>
<html>
<head>
<meta charset="utf-8"/>
<style>
  * { box-sizing: border-box; margin: 0; padding: 0; font-family: -apple-system, BlinkMacSystemFont, "JetBrains Mono", monospace; }
  body { background: rgba(20, 22, 36, 0.86); color: #c0caf5; padding: 14px; }
  .hdr { display: flex; justify-content: space-between; align-items: center; margin-bottom: 12px; border-bottom: 1px solid rgba(255,255,255,0.08); padding-bottom: 8px; }
  .title { font-size: 14px; font-weight: 700; color: #fff; }
  .badge { font-size: 10px; font-weight: 700; padding: 3px 8px; border-radius: 99px; background: %s33; color: %s; border: 1px solid %s66; }
  .card { background: rgba(36, 40, 59, 0.8); border: 1px solid rgba(122,162,247,0.25); border-radius: 10px; padding: 10px; margin-bottom: 10px; }
  .big { font-size: 20px; font-weight: 700; color: %s; margin-top: 4px; }
  .sub { font-size: 11px; color: #7982a9; }
  .row { display: flex; justify-content: space-between; font-size: 12px; padding: 6px 0; border-bottom: 1px solid rgba(255,255,255,0.06); }
  .row:last-child { border-bottom: none; }
</style>
</head>
<body>
  <div class="hdr">
    <div class="title">%s %s</div>
    <span class="badge" id="statusBadge">%s</span>
  </div>
  <div class="card">
    <div class="sub">%s</div>
    <div class="big" id="liveVal">%s</div>
  </div>
  <div class="card">%s</div>
  <script>
    window.onOmaCoveUpdate = function(data) {
      if (!data) return;
      if (data.badge_text) document.getElementById('liveVal').textContent = data.badge_text;
      if (data.status) document.getElementById('statusBadge').textContent = data.status.toUpperCase();
    };
  </script>
</body>
</html>`, accent, accent, accent, accent, p.Icon, p.Title, strings.ToUpper(p.Status), p.Subtitle, p.BadgeText, rowsHTML.String())
}

// languageNote tells the AI which language the panel's texts are in: the UI's.
func languageNote() string {
	lang := "German"
	if Language() == "en" {
		lang = "English"
	}
	return "\n\nLANGUAGE: Write every text the user sees (title, subtitle, labels, badge, rows, action labels, error texts of the command) in " + lang + ", unless the user's request clearly asks for another language."
}

func truncateStr(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

// timeZoneNote: APIs answer in UTC, the user reads the panel in local time.
const timeZoneNote = `

TIMES: APIs usually return timestamps in UTC (e.g. "2026-11-09T10:05:00.000+0000" or "...Z"). Never display them by slicing the string – convert them to the Mac's local time first (Python: datetime.fromisoformat(v.replace("Z","+00:00")) after turning "+0000" into "+00:00", then .astimezone(); a value without offset counts as UTC). Compare timestamps as datetimes or in UTC, not as local display strings.`
