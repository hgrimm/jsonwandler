package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// Standard-Prompts je Filtersyntax. Im Browser überschreibbar ("globaler Prompt").
var defaultGlobalPrompts = map[string]string{
	"jq": `Du bist Experte für jq. Erzeuge Filter für gojq (Go-Implementierung von jq 1.7).
Besonderheiten der Umgebung: input/inputs sind nicht verfügbar, $ENV ist leer, Objektschlüssel werden alphabetisch sortiert ausgegeben.
Bevorzuge kurze, gut lesbare Filter. Soll das Ergebnis eine Tabelle werden (CSV, Markdown, HTML, SQL), liefere ein Array von Objekten mit flachen Feldern.`,
	"gjson": `Du bist Experte für die GJSON-Pfadsyntax (github.com/tidwall/gjson). Verwende ausschließlich GJSON-Syntax, keine jq-Syntax.
Verfügbar: Pfade mit Punkt, Wildcards * und ?, # für Array-Länge bzw. alle Elemente (#.feld), Abfragen #(bedingung) und #(bedingung)#,
Modifier wie @reverse, @flatten, @keys, @values, @join, @this, @pretty sowie der eigene Modifier @uniq (entfernt doppelte Array-Elemente),
Verkettung mit |, Multipaths {…} und […]. Bei JSON-Lines-Eingaben beginnt der Pfad mit '..'.`,
}

var syntaxNames = map[string]string{"jq": "jq (gojq)", "gjson": "GJSON"}

type aiSuggestReq struct {
	aiConfig
	Mode          string `json:"mode"`
	Prompt        string `json:"prompt"`
	GlobalPrompt  string `json:"globalPrompt"`
	CurrentFilter string `json:"currentFilter"`
	Format        string `json:"format"`
	Input         string `json:"input"`
	Slurp         bool   `json:"slurp"`
	Context       string `json:"context"`  // none | schema | sample
	MaxChars      int    `json:"maxChars"` // Obergrenze für den Datenkontext
	Count         int    `json:"count"`    // Anzahl Vorschläge (1–5)
	Repair        bool   `json:"repair"`   // bei Fehlschlag einmal nachbessern lassen
	DryRun        bool   `json:"dryRun"`   // nur zeigen, was gesendet würde
}

type aiSuggestion struct {
	Filter      string `json:"filter"`
	Explanation string `json:"explanation"`
	OK          bool   `json:"ok"`
	Unchecked   bool   `json:"unchecked,omitempty"`
	Count       int    `json:"count"`
	Preview     string `json:"preview,omitempty"`
	Error       string `json:"error,omitempty"`
}

type aiSent struct {
	Provider     string `json:"provider"`
	Model        string `json:"model"`
	Context      string `json:"context"`
	Chars        int    `json:"chars"`
	Calls        int    `json:"calls"`
	InputTokens  int    `json:"inputTokens"`
	OutputTokens int    `json:"outputTokens"`
}

type aiSuggestResp struct {
	Suggestions []aiSuggestion `json:"suggestions"`
	Repaired    bool           `json:"repaired,omitempty"`
	System      string         `json:"system,omitempty"` // nur bei dryRun
	User        string         `json:"user,omitempty"`   // nur bei dryRun
	Sent        *aiSent        `json:"sent,omitempty"`
	Error       string         `json:"error,omitempty"`
	Millis      float64        `json:"ms"`
}

func (s *server) handleAIInfo(w http.ResponseWriter, _ *http.Request) {
	keys := map[string]bool{}
	if s.aiEnvKeys {
		for p := range providerNames {
			keys[p] = envKey(p) != ""
		}
	}
	writeAny(w, http.StatusOK, map[string]any{
		"enabled":        s.aiEnabled,
		"customURL":      s.aiCustomURL,
		"serverKeys":     keys,
		"defaultPrompts": defaultGlobalPrompts,
	})
}

func (s *server) handleAIModels(w http.ResponseWriter, r *http.Request) {
	if !s.aiEnabled {
		writeAny(w, http.StatusForbidden, map[string]string{"error": "KI-Funktionen sind auf diesem Server deaktiviert"})
		return
	}
	var cfg aiConfig
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&cfg); err != nil {
		writeAny(w, http.StatusBadRequest, map[string]string{"error": "ungültige Anfrage"})
		return
	}
	cfg, err := s.resolve(cfg, false)
	if err != nil {
		writeAny(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	models, err := s.aiModels(ctx, cfg)
	if err != nil {
		writeAny(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeAny(w, http.StatusOK, map[string]any{"models": models})
}

func (s *server) handleAISuggest(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	fail := func(code int, err error) {
		writeAny(w, code, aiSuggestResp{Error: err.Error(), Millis: since(start)})
	}
	if !s.aiEnabled {
		fail(http.StatusForbidden, errors.New("KI-Funktionen sind auf diesem Server deaktiviert"))
		return
	}
	var req aiSuggestReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, s.maxBytes)).Decode(&req); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			fail(http.StatusRequestEntityTooLarge, fmt.Errorf("Eingabe zu groß (max. %d MB)", s.maxBytes>>20))
			return
		}
		fail(http.StatusBadRequest, errors.New("ungültige Anfrage: "+err.Error()))
		return
	}
	if req.Mode == "" {
		req.Mode = "jq"
	}
	if _, ok := syntaxNames[req.Mode]; !ok {
		fail(http.StatusBadRequest, fmt.Errorf("unbekannter Modus %q", req.Mode))
		return
	}
	if strings.TrimSpace(req.Prompt) == "" {
		fail(http.StatusUnprocessableEntity, errors.New("bitte beschreiben, was der Filter tun soll"))
		return
	}
	req.Count = clamp(req.Count, 1, 5, 3)
	req.MaxChars = clamp(req.MaxChars, 500, 100_000, 6000)
	switch req.Context {
	case "none", "schema", "sample":
	default:
		req.Context = "schema"
	}

	system, user, err := buildPrompts(req)
	if err != nil {
		fail(http.StatusUnprocessableEntity, err)
		return
	}
	sent := &aiSent{
		Provider: providerNames[req.Provider], Model: req.Model, Context: req.Context,
		Chars: utf8.RuneCountInString(system) + utf8.RuneCountInString(user),
	}
	if req.DryRun {
		writeAny(w, http.StatusOK, aiSuggestResp{System: system, User: user, Sent: sent, Millis: since(start)})
		return
	}

	cfg, err := s.resolve(req.aiConfig, true)
	if err != nil {
		fail(http.StatusUnprocessableEntity, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.aiTimeout)
	defer cancel()

	msgs := []chatMsg{{"user", user}}
	text, usage, err := s.aiChat(ctx, cfg, system, msgs)
	sent.Calls, sent.InputTokens, sent.OutputTokens = 1, usage.In, usage.Out
	if err != nil {
		fail(http.StatusBadGateway, err)
		return
	}
	sugs, err := parseSuggestions(text, req.Count)
	if err != nil {
		fail(http.StatusBadGateway, err)
		return
	}
	validateAll(r.Context(), sugs, req)

	resp := aiSuggestResp{Suggestions: sugs, Sent: sent}
	if req.Repair && needsRepair(sugs) {
		msgs = append(msgs, chatMsg{"assistant", text}, chatMsg{"user", repairPrompt(sugs)})
		sent.Chars += utf8.RuneCountInString(text) + utf8.RuneCountInString(msgs[2].Content)
		text2, usage2, err := s.aiChat(ctx, cfg, system, msgs)
		sent.Calls++
		sent.InputTokens += usage2.In
		sent.OutputTokens += usage2.Out
		if err == nil {
			if sugs2, err := parseSuggestions(text2, req.Count); err == nil {
				validateAll(r.Context(), sugs2, req)
				resp.Suggestions, resp.Repaired = sugs2, true
			}
		}
	}
	resp.Millis = since(start)
	writeAny(w, http.StatusOK, resp)
}

// buildPrompts erzeugt System- und Benutzernachricht. Genau diese Texte gehen an den Anbieter.
func buildPrompts(req aiSuggestReq) (system, user string, err error) {
	global := strings.TrimSpace(req.GlobalPrompt)
	if global == "" {
		global = defaultGlobalPrompts[req.Mode]
	}
	system = global + "\n\n" + fmt.Sprintf(`Antworte ausschließlich mit einem JSON-Objekt – kein Markdown, kein Text davor oder danach – in genau dieser Form:
{"suggestions":[{"filter":"<Filterausdruck>","explanation":"<kurze Erklärung in der Sprache der Anfrage>"}]}
Liefere bis zu %d unterschiedliche Vorschläge, den besten zuerst. Jeder Filter muss unverändert als %s-Ausdruck funktionieren.`,
		req.Count, syntaxNames[req.Mode])

	var b strings.Builder
	fmt.Fprintf(&b, "Filtersyntax: %s\n", syntaxNames[req.Mode])
	if req.Format != "" {
		fmt.Fprintf(&b, "Ausgabeformat in der App: %s\n", req.Format)
	}
	if req.Mode == "jq" && req.Slurp {
		b.WriteString("Slurp ist aktiv: alle Eingabewerte werden vorab zu einem Array zusammengefasst (wie jq -s).\n")
	}
	if f := strings.TrimSpace(req.CurrentFilter); f != "" {
		fmt.Fprintf(&b, "Aktueller Filter (darf als Ausgangspunkt dienen): %s\n", f)
	}
	b.WriteString("\nAnfrage:\n" + strings.TrimSpace(req.Prompt) + "\n\n")

	desc, err := describeInput(req.Input, req.Context, req.MaxChars)
	if err != nil {
		return "", "", fmt.Errorf("Eingabedaten nicht lesbar – %v", err)
	}
	switch {
	case req.Context == "none":
		b.WriteString("Es werden keine Eingabedaten mitgeschickt.")
	case desc == "":
		b.WriteString("Es sind keine Eingabedaten vorhanden.")
	default:
		b.WriteString(desc)
	}
	return system, b.String(), nil
}

// parseSuggestions liest die Modellantwort robust ein (Codeblöcke, Text drumherum, deutsche Schlüssel).
func parseSuggestions(text string, max int) ([]aiSuggestion, error) {
	t := strings.TrimSpace(text)
	if strings.HasPrefix(t, "```") { // Markdown-Codeblock entfernen
		if nl := strings.IndexByte(t, '\n'); nl >= 0 {
			t = t[nl+1:]
		} else {
			t = strings.TrimPrefix(t, "```")
		}
		t = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(t), "```"))
	}
	type item struct {
		Filter      string `json:"filter"`
		Explanation string `json:"explanation"`
		Erklaerung  string `json:"erklaerung"`
	}
	var out []aiSuggestion
	seen := map[string]bool{}
	add := func(it item) {
		f := strings.TrimSpace(it.Filter)
		if f == "" || seen[f] || len(out) >= max {
			return
		}
		seen[f] = true
		expl := it.Explanation
		if expl == "" {
			expl = it.Erklaerung
		}
		out = append(out, aiSuggestion{Filter: f, Explanation: strings.TrimSpace(expl)})
	}
	if i, j := strings.IndexByte(t, '{'), strings.LastIndexByte(t, '}'); i >= 0 && j > i {
		var r struct {
			Suggestions []item `json:"suggestions"`
			Vorschlaege []item `json:"vorschlaege"`
			item
		}
		if json.Unmarshal([]byte(t[i:j+1]), &r) == nil {
			for _, it := range append(r.Suggestions, r.Vorschlaege...) {
				add(it)
			}
			add(r.item)
			if len(out) > 0 {
				return out, nil
			}
		}
	}
	// Fallback: Modell hat nur einen nackten Filter geliefert.
	if t != "" && !strings.Contains(t, "\n\n") && len(t) < 2000 && !strings.HasPrefix(t, "{\"") {
		add(item{Filter: strings.Trim(t, "`"), Explanation: "(Antwort ohne JSON-Struktur übernommen)"})
		return out, nil
	}
	return nil, errors.New("die KI-Antwort enthielt keine verwertbaren Vorschläge")
}

// validateAll führt jeden Vorschlag lokal gegen die Eingabe aus. Dabei verlassen keine Daten den Server.
func validateAll(parent context.Context, sugs []aiSuggestion, req aiSuggestReq) {
	for i := range sugs {
		sg := &sugs[i]
		if strings.TrimSpace(req.Input) == "" {
			sg.Unchecked = true
			sg.Error = "nicht geprüft – keine Eingabedaten"
			continue
		}
		ctx, cancel := context.WithTimeout(parent, 5*time.Second)
		res, warn, err := runFilter(ctx, Request{Mode: req.Mode, Input: req.Input, Filter: sg.Filter, Slurp: req.Slurp})
		cancel()
		if err != nil {
			sg.Error = err.Error()
			continue
		}
		sg.Count = len(res)
		if len(res) == 0 {
			sg.Error = "liefert kein Ergebnis"
			if warn != "" {
				sg.Error = warn
			}
			continue
		}
		out, err := render(res, "json-compact", Options{})
		if err != nil {
			sg.Error = err.Error()
			continue
		}
		out = strings.TrimSpace(out)
		if utf8.RuneCountInString(out) > 300 {
			out = string([]rune(out)[:300]) + " …"
		}
		sg.Preview = out
		sg.OK = true
	}
}

func needsRepair(sugs []aiSuggestion) bool {
	for _, s := range sugs {
		if s.OK || s.Unchecked {
			return false
		}
	}
	return len(sugs) > 0
}

func repairPrompt(sugs []aiSuggestion) string {
	var b strings.Builder
	b.WriteString("Ich habe die Vorschläge lokal gegen die Eingabedaten ausgeführt. Keiner hat funktioniert:\n")
	for _, s := range sugs {
		fmt.Fprintf(&b, "- %s → %s\n", s.Filter, s.Error)
	}
	b.WriteString("Bitte liefere korrigierte Vorschläge im selben JSON-Format.")
	return b.String()
}

func clamp(v, lo, hi, def int) int {
	if v == 0 {
		return def
	}
	return max(lo, min(hi, v))
}

func since(t time.Time) float64 { return float64(time.Since(t).Microseconds()) / 1000 }

func writeAny(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
}
