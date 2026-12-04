package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/itchyny/gojq"
	"github.com/tidwall/gjson"
)

func init() {
	// @uniq entfernt doppelte Array-Elemente (Vergleich über den Rohtext), z. B. "#.tags|@flatten|@uniq".
	gjson.AddModifier("uniq", func(json, arg string) string {
		seen := make(map[string]struct{})
		var out []string
		for _, item := range gjson.Parse(json).Array() {
			if _, ok := seen[item.Raw]; !ok {
				seen[item.Raw] = struct{}{}
				out = append(out, item.Raw)
			}
		}
		return "[" + strings.Join(out, ",") + "]"
	})
}

// maxResults begrenzt die Ergebnisanzahl (Schutz vor Endlos-Generatoren wie range(infinite)).
const maxResults = 1_000_000

// runFilter führt den Filter im gewählten Modus aus.
// Rückgabe: Ergebnisliste, optionaler Hinweis, Fehler.
func runFilter(ctx context.Context, req Request) ([]any, string, error) {
	switch strings.ToLower(req.Mode) {
	case "", "jq":
		res, err := runJQ(ctx, req.Input, req.Filter, req.Slurp)
		return res, "", err
	case "gjson":
		return runGJSON(req.Input, req.Filter)
	}
	return nil, "", fmt.Errorf("unbekannter Modus %q (erlaubt: jq, gjson)", req.Mode)
}

func runJQ(ctx context.Context, input, filter string, slurp bool) ([]any, error) {
	if strings.TrimSpace(filter) == "" {
		filter = "."
	}
	q, err := gojq.Parse(filter)
	if err != nil {
		var pe *gojq.ParseError
		if errors.As(err, &pe) {
			line, col := lineCol(filter, pe.Offset)
			return nil, fmt.Errorf("jq-Syntaxfehler bei Zeile %d, Spalte %d: %v", line, col, err)
		}
		return nil, fmt.Errorf("jq-Syntaxfehler: %v", err)
	}
	// Leeres Environment: $ENV/env sollen keine Server-Variablen preisgeben.
	code, err := gojq.Compile(q, gojq.WithEnvironLoader(func() []string { return nil }))
	if err != nil {
		return nil, fmt.Errorf("jq-Fehler: %v", err)
	}

	var inputs []any
	if strings.TrimSpace(input) != "" {
		vals, err := decodeStream(input, false)
		if err != nil {
			return nil, err
		}
		for _, v := range vals {
			inputs = append(inputs, toGojq(v))
		}
	}
	switch {
	case slurp:
		arr := inputs
		if arr == nil {
			arr = []any{}
		}
		inputs = []any{arr}
	case len(inputs) == 0:
		inputs = []any{nil} // wie jq -n
	}

	var out []any
	for _, in := range inputs {
		iter := code.RunWithContext(ctx, in)
		for {
			v, ok := iter.Next()
			if !ok {
				break
			}
			if err, isErr := v.(error); isErr {
				var he *gojq.HaltError
				if errors.As(err, &he) && he.Value() == nil {
					return out, nil // halt
				}
				if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
					return nil, errors.New("Zeitlimit überschritten – Filter zu aufwendig oder endlos")
				}
				return nil, fmt.Errorf("jq-Laufzeitfehler: %v", err)
			}
			out = append(out, v)
			if len(out) > maxResults {
				return nil, fmt.Errorf("mehr als %d Ergebnisse – bitte Filter einschränken", maxResults)
			}
		}
	}
	return out, nil
}

func runGJSON(input, path string) ([]any, string, error) {
	path = strings.TrimSpace(path)
	if strings.TrimSpace(input) == "" {
		return nil, "Keine Eingabe", nil
	}
	if path == "" || path == "@this" {
		vals, err := decodeStream(input, true)
		return vals, "", err
	}
	jsonLines := strings.HasPrefix(path, "..")
	if !jsonLines && !gjson.Valid(input) {
		vals, err := decodeStream(input, true)
		if err != nil {
			return nil, "", err
		}
		if len(vals) > 1 {
			return nil, "", errors.New("die Eingabe enthält mehrere JSON-Werte (JSON Lines) – GJSON-Pfad mit '..' beginnen, z. B. '..#.name'")
		}
		return nil, "", errors.New("ungültiges JSON")
	}
	res := gjson.Get(input, path)
	if !res.Exists() {
		return nil, "Der Pfad liefert kein Ergebnis", nil
	}
	if res.Raw != "" {
		if vals, err := decodeStream(res.Raw, true); err == nil {
			return vals, "", nil
		}
	}
	return []any{ordered(res.Value())}, "", nil
}
