package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
)

// Anbieter-Endpunkte (Variablen, damit Tests sie auf httptest-Server umbiegen können).
var (
	anthropicBaseURL = "https://api.anthropic.com/v1"
	openaiBaseURL    = "https://api.openai.com/v1"
	googleBaseURL    = "https://generativelanguage.googleapis.com/v1beta"
)

var providerNames = map[string]string{
	"anthropic": "Anthropic",
	"openai":    "OpenAI",
	"google":    "Google Gemini",
	"compat":    "OpenAI-kompatibler Endpunkt",
}

// Umgebungsvariablen für serverseitige Tokens (nur mit -ai-env-keys).
var providerEnvKeys = map[string][]string{
	"anthropic": {"ANTHROPIC_API_KEY"},
	"openai":    {"OPENAI_API_KEY"},
	"google":    {"GEMINI_API_KEY", "GOOGLE_API_KEY"},
	"compat":    {"JSONWANDLER_COMPAT_API_KEY"},
}

// aiConfig kommt mit jeder Anfrage aus dem Browser; der Server speichert nichts davon.
type aiConfig struct {
	Provider string `json:"provider"` // anthropic | openai | google | compat
	APIKey   string `json:"apiKey"`
	Model    string `json:"model"`
	BaseURL  string `json:"baseURL"` // nur compat, z. B. http://localhost:11434/v1
}

type chatMsg struct {
	Role    string // "user" | "assistant"
	Content string
}

type aiUsage struct{ In, Out int }

func envKey(provider string) string {
	for _, k := range providerEnvKeys[provider] {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}

// resolve prüft die Konfiguration und ergänzt ggf. den Server-Token.
func (s *server) resolve(cfg aiConfig, needModel bool) (aiConfig, error) {
	if _, ok := providerNames[cfg.Provider]; !ok {
		return cfg, fmt.Errorf("unbekannter KI-Anbieter %q", cfg.Provider)
	}
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	cfg.Model = strings.TrimPrefix(strings.TrimSpace(cfg.Model), "models/")
	if cfg.APIKey == "" && s.aiEnvKeys {
		cfg.APIKey = envKey(cfg.Provider)
	}
	if cfg.Provider == "compat" {
		if !s.aiCustomURL {
			return cfg, errors.New("eigene Basis-URLs sind auf diesem Server deaktiviert (Start mit -ai-custom-url=on)")
		}
		u, err := url.Parse(strings.TrimSpace(cfg.BaseURL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return cfg, errors.New("bitte eine gültige Basis-URL angeben, z. B. http://localhost:11434/v1")
		}
		cfg.BaseURL = strings.TrimRight(u.String(), "/")
	} else if cfg.APIKey == "" {
		return cfg, fmt.Errorf("kein API-Token für %s hinterlegt – bitte in den KI-Einstellungen eintragen", providerNames[cfg.Provider])
	}
	if needModel && cfg.Model == "" {
		return cfg, errors.New("bitte in den KI-Einstellungen ein Modell auswählen")
	}
	return cfg, nil
}

// aiChat schickt System-Prompt und Nachrichten an den Anbieter und liefert den Antworttext.
func (s *server) aiChat(ctx context.Context, cfg aiConfig, system string, msgs []chatMsg) (string, aiUsage, error) {
	switch cfg.Provider {
	case "anthropic":
		return s.chatAnthropic(ctx, cfg, system, msgs)
	case "google":
		return s.chatGoogle(ctx, cfg, system, msgs)
	default:
		return s.chatOpenAI(ctx, cfg, system, msgs)
	}
}

func (s *server) chatAnthropic(ctx context.Context, cfg aiConfig, system string, msgs []chatMsg) (string, aiUsage, error) {
	type msg struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	body := map[string]any{"model": cfg.Model, "max_tokens": 4096, "system": system}
	var ms []msg
	for _, m := range msgs {
		ms = append(ms, msg{m.Role, m.Content})
	}
	body["messages"] = ms
	var resp struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
		Usage      struct {
			In  int `json:"input_tokens"`
			Out int `json:"output_tokens"`
		} `json:"usage"`
	}
	err := s.doJSON(ctx, "POST", anthropicBaseURL+"/messages", anthropicHeaders(cfg), body, &resp)
	if err != nil {
		return "", aiUsage{}, err
	}
	var b strings.Builder
	for _, c := range resp.Content {
		if c.Type == "text" {
			b.WriteString(c.Text)
		}
	}
	if b.Len() == 0 {
		return "", aiUsage{}, fmt.Errorf("leere Antwort von Anthropic (stop_reason: %s)", resp.StopReason)
	}
	return b.String(), aiUsage{resp.Usage.In, resp.Usage.Out}, nil
}

func anthropicHeaders(cfg aiConfig) map[string]string {
	return map[string]string{"x-api-key": cfg.APIKey, "anthropic-version": "2023-06-01"}
}

func (s *server) chatOpenAI(ctx context.Context, cfg aiConfig, system string, msgs []chatMsg) (string, aiUsage, error) {
	type msg struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	ms := []msg{{"system", system}}
	for _, m := range msgs {
		ms = append(ms, msg{m.Role, m.Content})
	}
	// Bewusst ohne temperature/max_tokens: Reasoning-Modelle lehnen diese Parameter teils ab.
	body := map[string]any{"model": cfg.Model, "messages": ms}
	base := openaiBaseURL
	if cfg.Provider == "compat" {
		base = cfg.BaseURL
	} else {
		body["response_format"] = map[string]string{"type": "json_object"}
	}
	var resp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
				Refusal string `json:"refusal"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			In  int `json:"prompt_tokens"`
			Out int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := s.doJSON(ctx, "POST", base+"/chat/completions", bearer(cfg), body, &resp); err != nil {
		return "", aiUsage{}, err
	}
	if len(resp.Choices) == 0 {
		return "", aiUsage{}, errors.New("leere Antwort vom Anbieter")
	}
	c := resp.Choices[0]
	if c.Message.Content == "" {
		if c.Message.Refusal != "" {
			return "", aiUsage{}, fmt.Errorf("Anfrage vom Modell abgelehnt: %s", c.Message.Refusal)
		}
		return "", aiUsage{}, fmt.Errorf("leere Antwort vom Anbieter (finish_reason: %s)", c.FinishReason)
	}
	return c.Message.Content, aiUsage{resp.Usage.In, resp.Usage.Out}, nil
}

func bearer(cfg aiConfig) map[string]string {
	if cfg.APIKey == "" {
		return nil // z. B. lokales Ollama
	}
	return map[string]string{"Authorization": "Bearer " + cfg.APIKey}
}

func (s *server) chatGoogle(ctx context.Context, cfg aiConfig, system string, msgs []chatMsg) (string, aiUsage, error) {
	type part struct {
		Text string `json:"text"`
	}
	type content struct {
		Role  string `json:"role,omitempty"`
		Parts []part `json:"parts"`
	}
	var cs []content
	for _, m := range msgs {
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		cs = append(cs, content{role, []part{{m.Content}}})
	}
	body := map[string]any{
		"systemInstruction": content{Parts: []part{{system}}},
		"contents":          cs,
		"generationConfig":  map[string]any{"responseMimeType": "application/json"},
	}
	var resp struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text    string `json:"text"`
					Thought bool   `json:"thought"`
				} `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
		PromptFeedback struct {
			BlockReason string `json:"blockReason"`
		} `json:"promptFeedback"`
		Usage struct {
			In  int `json:"promptTokenCount"`
			Out int `json:"candidatesTokenCount"`
		} `json:"usageMetadata"`
	}
	u := googleBaseURL + "/models/" + url.PathEscape(cfg.Model) + ":generateContent"
	if err := s.doJSON(ctx, "POST", u, map[string]string{"x-goog-api-key": cfg.APIKey}, body, &resp); err != nil {
		return "", aiUsage{}, err
	}
	if resp.PromptFeedback.BlockReason != "" {
		return "", aiUsage{}, fmt.Errorf("Anfrage von Google blockiert: %s", resp.PromptFeedback.BlockReason)
	}
	if len(resp.Candidates) == 0 {
		return "", aiUsage{}, errors.New("leere Antwort von Google Gemini")
	}
	var b strings.Builder
	for _, p := range resp.Candidates[0].Content.Parts {
		if !p.Thought {
			b.WriteString(p.Text)
		}
	}
	if b.Len() == 0 {
		return "", aiUsage{}, fmt.Errorf("leere Antwort von Google Gemini (finishReason: %s)", resp.Candidates[0].FinishReason)
	}
	return b.String(), aiUsage{resp.Usage.In, resp.Usage.Out}, nil
}

// aiModels fragt die Modellliste beim Anbieter ab (kostet keine Tokens; dient auch als Verbindungstest).
func (s *server) aiModels(ctx context.Context, cfg aiConfig) ([]string, error) {
	var ids []string
	switch cfg.Provider {
	case "anthropic":
		var resp struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := s.doJSON(ctx, "GET", anthropicBaseURL+"/models?limit=1000", anthropicHeaders(cfg), nil, &resp); err != nil {
			return nil, err
		}
		for _, m := range resp.Data {
			ids = append(ids, m.ID) // Anthropic liefert bereits neueste zuerst
		}
		return ids, nil
	case "google":
		var resp struct {
			Models []struct {
				Name    string   `json:"name"`
				Methods []string `json:"supportedGenerationMethods"`
			} `json:"models"`
		}
		if err := s.doJSON(ctx, "GET", googleBaseURL+"/models?pageSize=1000", map[string]string{"x-goog-api-key": cfg.APIKey}, nil, &resp); err != nil {
			return nil, err
		}
		for _, m := range resp.Models {
			for _, meth := range m.Methods {
				if meth == "generateContent" {
					ids = append(ids, strings.TrimPrefix(m.Name, "models/"))
					break
				}
			}
		}
	default:
		base := openaiBaseURL
		if cfg.Provider == "compat" {
			base = cfg.BaseURL
		}
		var resp struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := s.doJSON(ctx, "GET", base+"/models", bearer(cfg), nil, &resp); err != nil {
			return nil, err
		}
		for _, m := range resp.Data {
			if cfg.Provider == "openai" && !isOpenAIChatModel(m.ID) {
				continue
			}
			ids = append(ids, m.ID)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	return ids, nil
}

func isOpenAIChatModel(id string) bool {
	for _, x := range []string{"embedding", "tts", "whisper", "dall-e", "image", "audio", "realtime",
		"moderation", "transcribe", "search", "babbage", "davinci", "sora", "computer-use"} {
		if strings.Contains(id, x) {
			return false
		}
	}
	return true
}

// doJSON führt einen HTTP-Aufruf aus und dekodiert die JSON-Antwort.
func (s *server) doJSON(ctx context.Context, method, u string, headers map[string]string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return errors.New("Zeitüberschreitung beim KI-Anbieter")
		}
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // URL nicht wiederholen
		}
		return fmt.Errorf("KI-Anbieter nicht erreichbar: %v", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("Antwort des KI-Anbieters unvollständig: %v", err)
	}
	if resp.StatusCode >= 300 {
		return providerError(resp.StatusCode, data)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("unerwartete Antwort des KI-Anbieters: %v", err)
	}
	return nil
}

func providerError(code int, body []byte) error {
	var e struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	msg := ""
	if json.Unmarshal(body, &e) == nil {
		var inner struct {
			Message string `json:"message"`
		}
		var str string
		switch {
		case json.Unmarshal(e.Error, &inner) == nil && inner.Message != "":
			msg = inner.Message
		case json.Unmarshal(e.Error, &str) == nil:
			msg = str
		default:
			msg = e.Message
		}
	}
	if msg == "" {
		msg = strings.TrimSpace(string(body))
		if len(msg) > 300 {
			msg = msg[:300] + "…"
		}
	}
	hint := "Fehler beim KI-Anbieter"
	switch {
	case code == 401 || code == 403:
		hint = "API-Token ungültig oder ohne Berechtigung"
	case code == 404:
		hint = "Modell oder Endpunkt nicht gefunden"
	case code == 429:
		hint = "Rate-Limit oder Kontingent beim Anbieter erschöpft"
	case code == 400 || code == 422:
		hint = "Anfrage vom Anbieter abgelehnt"
	case code >= 500:
		hint = "Störung beim KI-Anbieter"
	}
	return fmt.Errorf("%s (HTTP %d): %s", hint, code, msg)
}
