package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const aiPeople = `[{"name":"Anna","alter":34,"adresse":{"ort":"Graz"},"tags":["a"]},{"name":"Lukas","alter":28,"adresse":null,"extra":true}]`

func testServer() *server {
	return &server{
		maxBytes: 10 << 20, timeout: 5 * time.Second,
		aiEnabled: true, aiCustomURL: true, aiTimeout: 10 * time.Second,
		httpClient: &http.Client{Timeout: 10 * time.Second},
	}
}

func suggest(t *testing.T, s *server, req map[string]any) (int, aiSuggestResp) {
	t.Helper()
	body, _ := json.Marshal(req)
	rec := httptest.NewRecorder()
	s.handleAISuggest(rec, httptest.NewRequest("POST", "/api/ai/suggest", strings.NewReader(string(body))))
	var resp aiSuggestResp
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad response %q: %v", rec.Body.String(), err)
	}
	return rec.Code, resp
}

// mock startet einen Fake-Anbieter; handle bekommt den dekodierten Request-Body.
func mock(t *testing.T, handle func(r *http.Request, body map[string]any) any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &body)
		resp := handle(r, body)
		if code, ok := resp.(int); ok {
			w.WriteHeader(code)
			w.Write([]byte(`{"error":{"message":"invalid x-api-key"}}`))
			return
		}
		json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(srv.Close)
	return srv
}

const twoSuggestions = "```json\n{\"suggestions\":[{\"filter\":\".[] | .name\",\"explanation\":\"Namen\"},{\"filter\":\"foo\",\"explanation\":\"kaputt\"}]}\n```"

func TestSchemaContextHasNoValues(t *testing.T) {
	_, user, err := buildPrompts(aiSuggestReq{Mode: "jq", Prompt: "Namen", Input: aiPeople, Context: "schema", Count: 3})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"name": "string"`, `"alter": "number"`, `"ort": "string"`, `"extra": "boolean"`, "Array mit 2 Elementen"} {
		if !strings.Contains(user, want) {
			t.Errorf("schema fehlt %q:\n%s", want, user)
		}
	}
	for _, leak := range []string{"Anna", "Graz", "34"} {
		if strings.Contains(user, leak) {
			t.Errorf("Wert %q im Schema-Kontext:\n%s", leak, user)
		}
	}
}

func TestSampleAndNoneContext(t *testing.T) {
	big := `[1,2,3,4,5,"` + strings.Repeat("x", 200) + `"]`
	_, user, _ := buildPrompts(aiSuggestReq{Mode: "gjson", Prompt: "p", Input: big, Context: "sample", Count: 1, MaxChars: 6000})
	if !strings.Contains(user, "1,\n  2,\n  3\n]") || strings.Contains(user, "4") && strings.Contains(user, "5,") {
		t.Errorf("sample nicht gekürzt:\n%s", user)
	}
	_, user, _ = buildPrompts(aiSuggestReq{Mode: "jq", Prompt: "p", Input: aiPeople, Context: "none", Count: 1})
	if strings.Contains(user, "name") || !strings.Contains(user, "keine Eingabedaten mitgeschickt") {
		t.Errorf("none-Kontext enthält Daten:\n%s", user)
	}
	_, user, _ = buildPrompts(aiSuggestReq{Mode: "jq", Prompt: "p", Input: aiPeople, Context: "sample", Count: 1, MaxChars: 500})
	if !strings.HasSuffix(user, "… (gekürzt)") && len([]rune(user)) > 900 {
		t.Errorf("MaxChars nicht eingehalten")
	}
}

func TestGlobalPromptAndFormatInstructions(t *testing.T) {
	sys, _, _ := buildPrompts(aiSuggestReq{Mode: "jq", Prompt: "p", GlobalPrompt: "Nutze immer map().", Count: 2})
	if !strings.HasPrefix(sys, "Nutze immer map().") || !strings.Contains(sys, `{"suggestions":[`) || !strings.Contains(sys, "bis zu 2") {
		t.Errorf("system prompt:\n%s", sys)
	}
	sys, _, _ = buildPrompts(aiSuggestReq{Mode: "gjson", Prompt: "p", Count: 1})
	if !strings.Contains(sys, "GJSON-Pfadsyntax") {
		t.Errorf("Standardprompt fehlt:\n%s", sys)
	}
}

func TestParseSuggestions(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{twoSuggestions, []string{".[] | .name", "foo"}},
		{`Hier: {"vorschlaege":[{"filter":"#.name","erklaerung":"x"},{"filter":"#.name"}]} fertig`, []string{"#.name"}},
		{`{"filter":".a","explanation":"e"}`, []string{".a"}},
		{"`.[] | select(.x)`", []string{".[] | select(.x)"}},
	}
	for _, c := range cases {
		got, err := parseSuggestions(c.in, 5)
		if err != nil {
			t.Fatalf("%q: %v", c.in, err)
		}
		var fs []string
		for _, g := range got {
			fs = append(fs, g.Filter)
		}
		if strings.Join(fs, "§") != strings.Join(c.want, "§") {
			t.Errorf("%q → %q, want %q", c.in, fs, c.want)
		}
	}
	if _, err := parseSuggestions("Tut mir leid.\n\nIch kann das nicht.", 3); err == nil {
		t.Error("Prosa sollte abgelehnt werden")
	}
	if got, _ := parseSuggestions(twoSuggestions, 1); len(got) != 1 {
		t.Errorf("max nicht beachtet: %d", len(got))
	}
}

func TestAnthropicSuggestAndValidation(t *testing.T) {
	srv := mock(t, func(r *http.Request, body map[string]any) any {
		if r.URL.Path != "/messages" || r.Header.Get("x-api-key") != "sk-test" || r.Header.Get("anthropic-version") == "" {
			t.Errorf("request: %s %v", r.URL.Path, r.Header)
		}
		if body["model"] != "claude-test" || !strings.Contains(body["system"].(string), "jq") {
			t.Errorf("body: %v", body)
		}
		return map[string]any{
			"content": []map[string]string{{"type": "text", "text": twoSuggestions}},
			"usage":   map[string]int{"input_tokens": 120, "output_tokens": 40},
		}
	})
	defer func(u string) { anthropicBaseURL = u }(anthropicBaseURL)
	anthropicBaseURL = srv.URL

	code, resp := suggest(t, testServer(), map[string]any{
		"provider": "anthropic", "apiKey": "sk-test", "model": "claude-test",
		"mode": "jq", "prompt": "alle Namen", "input": aiPeople, "repair": true,
	})
	if code != 200 || resp.Error != "" {
		t.Fatalf("%d %s", code, resp.Error)
	}
	if len(resp.Suggestions) != 2 || !resp.Suggestions[0].OK || resp.Suggestions[0].Count != 2 ||
		!strings.Contains(resp.Suggestions[0].Preview, "Anna") || resp.Suggestions[1].OK || resp.Suggestions[1].Error == "" {
		t.Fatalf("suggestions: %+v", resp.Suggestions)
	}
	if resp.Repaired || resp.Sent.Calls != 1 || resp.Sent.InputTokens != 120 || resp.Sent.Provider != "Anthropic" {
		t.Errorf("sent: %+v repaired=%v", resp.Sent, resp.Repaired)
	}
}

func TestOpenAIRepairRound(t *testing.T) {
	calls := 0
	srv := mock(t, func(r *http.Request, body map[string]any) any {
		calls++
		if r.Header.Get("Authorization") != "Bearer sk-o" || body["response_format"] == nil {
			t.Errorf("headers/body: %v %v", r.Header, body)
		}
		msgs := body["messages"].([]any)
		filter := "foo"
		if calls == 2 {
			if len(msgs) != 4 || !strings.Contains(msgs[3].(map[string]any)["content"].(string), "foo →") {
				t.Errorf("repair messages: %v", msgs)
			}
			filter = ".[] | .alter"
		}
		return map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"content": `{"suggestions":[{"filter":"` + filter + `","explanation":"e"}]}`}}},
			"usage":   map[string]int{"prompt_tokens": 10, "completion_tokens": 5},
		}
	})
	defer func(u string) { openaiBaseURL = u }(openaiBaseURL)
	openaiBaseURL = srv.URL

	_, resp := suggest(t, testServer(), map[string]any{
		"provider": "openai", "apiKey": "sk-o", "model": "gpt-test",
		"mode": "jq", "prompt": "Alter", "input": aiPeople, "repair": true,
	})
	if resp.Error != "" || !resp.Repaired || resp.Sent.Calls != 2 || resp.Sent.InputTokens != 20 ||
		len(resp.Suggestions) != 1 || !resp.Suggestions[0].OK || resp.Suggestions[0].Filter != ".[] | .alter" {
		t.Fatalf("resp: %+v sent=%+v", resp.Suggestions, resp.Sent)
	}
}

func TestGoogleSuggest(t *testing.T) {
	srv := mock(t, func(r *http.Request, body map[string]any) any {
		if r.URL.Path != "/models/gemini-test:generateContent" || r.Header.Get("x-goog-api-key") != "g-key" || body["systemInstruction"] == nil {
			t.Errorf("request: %s %v %v", r.URL.Path, r.Header, body)
		}
		return map[string]any{
			"candidates": []map[string]any{{"content": map[string]any{"parts": []map[string]any{
				{"text": "nachdenken…", "thought": true},
				{"text": `{"suggestions":[{"filter":"#","explanation":"Anzahl"}]}`},
			}}}},
			"usageMetadata": map[string]int{"promptTokenCount": 7, "candidatesTokenCount": 3},
		}
	})
	defer func(u string) { googleBaseURL = u }(googleBaseURL)
	googleBaseURL = srv.URL

	_, resp := suggest(t, testServer(), map[string]any{
		"provider": "google", "apiKey": "g-key", "model": "models/gemini-test",
		"mode": "gjson", "prompt": "Anzahl", "input": aiPeople,
	})
	if resp.Error != "" || len(resp.Suggestions) != 1 || !resp.Suggestions[0].OK || resp.Suggestions[0].Preview != "2" {
		t.Fatalf("resp: %+v err=%s", resp.Suggestions, resp.Error)
	}
}

func TestCompatWithoutKeyAndURLPolicy(t *testing.T) {
	srv := mock(t, func(r *http.Request, body map[string]any) any {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "" || body["response_format"] != nil {
			t.Errorf("compat request: %s %v %v", r.URL.Path, r.Header, body)
		}
		return map[string]any{"choices": []map[string]any{{"message": map[string]string{"content": ".[0] "}}}}
	})
	s := testServer()
	req := map[string]any{"provider": "compat", "baseURL": srv.URL + "/v1/", "model": "llama", "mode": "jq", "prompt": "erstes", "input": aiPeople}
	_, resp := suggest(t, s, req)
	if resp.Error != "" || len(resp.Suggestions) != 1 {
		t.Fatalf("compat: %+v %s", resp.Suggestions, resp.Error)
	}
	s.aiCustomURL = false
	code, resp := suggest(t, s, req)
	if code != 422 || !strings.Contains(resp.Error, "deaktiviert") {
		t.Fatalf("custom URL sollte gesperrt sein: %d %s", code, resp.Error)
	}
}

func TestProviderErrorsAndMissingKey(t *testing.T) {
	srv := mock(t, func(*http.Request, map[string]any) any { return 401 })
	defer func(u string) { anthropicBaseURL = u }(anthropicBaseURL)
	anthropicBaseURL = srv.URL
	code, resp := suggest(t, testServer(), map[string]any{"provider": "anthropic", "apiKey": "x", "model": "m", "prompt": "p"})
	if code != 502 || !strings.Contains(resp.Error, "API-Token ungültig") || !strings.Contains(resp.Error, "invalid x-api-key") {
		t.Fatalf("%d %s", code, resp.Error)
	}
	code, resp = suggest(t, testServer(), map[string]any{"provider": "openai", "model": "m", "prompt": "p"})
	if code != 422 || !strings.Contains(resp.Error, "kein API-Token") {
		t.Fatalf("%d %s", code, resp.Error)
	}
}

func TestEnvKeysOnlyWhenEnabled(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "from-env")
	s := testServer()
	if _, err := s.resolve(aiConfig{Provider: "openai", Model: "m"}, true); err == nil {
		t.Fatal("Umgebungs-Token ohne -ai-env-keys verwendet")
	}
	s.aiEnvKeys = true
	cfg, err := s.resolve(aiConfig{Provider: "openai", Model: "m"}, true)
	if err != nil || cfg.APIKey != "from-env" {
		t.Fatalf("%v %q", err, cfg.APIKey)
	}
}

func TestDryRunContactsNobody(t *testing.T) {
	defer func(u string) { anthropicBaseURL = u }(anthropicBaseURL)
	anthropicBaseURL = "http://127.0.0.1:1" // würde fehlschlagen
	code, resp := suggest(t, testServer(), map[string]any{"provider": "anthropic", "model": "m", "prompt": "Namen", "input": aiPeople, "dryRun": true})
	if code != 200 || resp.Error != "" || !strings.Contains(resp.User, "Namen") || resp.System == "" || resp.Sent.Chars == 0 {
		t.Fatalf("%d %+v", code, resp)
	}
}

func TestModelsLists(t *testing.T) {
	srv := mock(t, func(r *http.Request, _ map[string]any) any {
		switch r.URL.Path {
		case "/models":
			if r.Header.Get("x-goog-api-key") != "" {
				return map[string]any{"models": []map[string]any{
					{"name": "models/gemini-a", "supportedGenerationMethods": []string{"generateContent"}},
					{"name": "models/embed-x", "supportedGenerationMethods": []string{"embedContent"}},
				}}
			}
			return map[string]any{"data": []map[string]string{{"id": "gpt-b"}, {"id": "text-embedding-3"}, {"id": "gpt-a"}}}
		}
		return 404
	})
	defer func(o, g string) { openaiBaseURL, googleBaseURL = o, g }(openaiBaseURL, googleBaseURL)
	openaiBaseURL, googleBaseURL = srv.URL, srv.URL
	s := testServer()
	got, err := s.aiModels(t.Context(), aiConfig{Provider: "openai", APIKey: "k"})
	if err != nil || strings.Join(got, ",") != "gpt-b,gpt-a" {
		t.Errorf("openai: %v %v", got, err)
	}
	got, err = s.aiModels(t.Context(), aiConfig{Provider: "google", APIKey: "k"})
	if err != nil || strings.Join(got, ",") != "gemini-a" {
		t.Errorf("google: %v %v", got, err)
	}
}
