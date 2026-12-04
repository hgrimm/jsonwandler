package main

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// Datenkontext für KI-Anfragen. Es wird nie mehr gesendet als hier erzeugt.

const (
	schemaMaxArrayScan = 200 // so viele Array-Elemente fließen in das Schema ein
	schemaMaxDepth     = 12
	schemaMaxKeys      = 150 // Schlüssel pro Objekt
	sampleMaxArray     = 3   // Array-Elemente im Auszug
	sampleMaxString    = 80  // Zeichen pro String im Auszug
)

// describeInput beschreibt die Eingabe für die KI: Anzahl der Werte und je nach
// Modus nur die Struktur (Schlüssel + Typen, keine Werte) oder einen gekürzten Auszug.
func describeInput(input string, mode string, maxChars int) (string, error) {
	if mode == "none" || strings.TrimSpace(input) == "" {
		return "", nil
	}
	vals, err := decodeStream(input, true)
	if err != nil {
		return "", err
	}
	var v any = vals
	streamNote := fmt.Sprintf("Die Eingabe ist ein Strom aus %d JSON-Werten (JSON Lines); hier als Array dargestellt.\n", len(vals))
	if len(vals) == 1 {
		v = vals[0]
		streamNote = ""
	}
	var b strings.Builder
	b.WriteString(streamNote)
	if arr, ok := v.([]any); ok {
		fmt.Fprintf(&b, "Oberste Ebene: Array mit %d Elementen.\n", len(arr))
	}
	switch mode {
	case "sample":
		b.WriteString("Auszug der Daten (Arrays auf die ersten 3 Elemente, lange Strings gekürzt):\n")
		b.WriteString(toJSON(sampleOf(v, 0), "  "))
	default: // "schema"
		b.WriteString("Struktur der Daten (nur Schlüssel und Typen, keine Werte; Arrays zeigen den zusammengeführten Elementtyp):\n")
		b.WriteString(toJSON(schemaOf(v, 0), "  "))
	}
	return truncate(b.String(), maxChars), nil
}

func truncate(s string, maxChars int) string {
	if maxChars <= 0 || utf8.RuneCountInString(s) <= maxChars {
		return s
	}
	r := []rune(s)
	return string(r[:maxChars]) + "\n… (gekürzt)"
}

func typeName(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case *OMap, map[string]any:
		return "object"
	case []any:
		return "array"
	}
	return "number"
}

// schemaOf ersetzt alle Werte durch Typnamen; Array-Elemente werden zu einem Typ zusammengeführt.
func schemaOf(v any, depth int) any {
	if depth > schemaMaxDepth {
		return typeName(v)
	}
	switch t := v.(type) {
	case *OMap:
		m := newOMap()
		for i, k := range t.Keys {
			if i >= schemaMaxKeys {
				m.Set("…", fmt.Sprintf("%d weitere Schlüssel", len(t.Keys)-i))
				break
			}
			m.Set(k, schemaOf(t.Vals[k], depth+1))
		}
		return m
	case []any:
		if len(t) == 0 {
			return []any{}
		}
		var merged any
		for i, e := range t {
			if i >= schemaMaxArrayScan {
				break
			}
			s := schemaOf(e, depth+1)
			if i == 0 {
				merged = s
			} else {
				merged = mergeSchema(merged, s)
			}
		}
		return []any{merged}
	}
	return typeName(v)
}

func mergeSchema(a, b any) any {
	am, aObj := a.(*OMap)
	bm, bObj := b.(*OMap)
	if aObj && bObj {
		for _, k := range bm.Keys {
			if old, ok := am.Vals[k]; ok {
				am.Vals[k] = mergeSchema(old, bm.Vals[k])
			} else if len(am.Keys) < schemaMaxKeys {
				am.Set(k, bm.Vals[k])
			}
		}
		return am
	}
	aa, aArr := a.([]any)
	ba, bArr := b.([]any)
	if aArr && bArr {
		switch {
		case len(aa) == 0:
			return ba
		case len(ba) == 0:
			return aa
		}
		return []any{mergeSchema(aa[0], ba[0])}
	}
	// "null" neben einer Struktur: Struktur behalten
	if s, ok := b.(string); ok && s == "null" && (aObj || aArr) {
		return a
	}
	if s, ok := a.(string); ok && s == "null" && (bObj || bArr) {
		return b
	}
	return unionTypes(schemaTypeName(a), schemaTypeName(b))
}

func schemaTypeName(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return typeName(v)
}

func unionTypes(a, b string) string {
	set := map[string]bool{}
	for _, p := range strings.Split(a+"|"+b, "|") {
		set[p] = true
	}
	parts := make([]string, 0, len(set))
	for p := range set {
		parts = append(parts, p)
	}
	sort.Strings(parts)
	return strings.Join(parts, "|")
}

// sampleOf kürzt Arrays und lange Strings, behält aber echte Werte.
func sampleOf(v any, depth int) any {
	if depth > schemaMaxDepth {
		return "…"
	}
	switch t := v.(type) {
	case *OMap:
		m := newOMap()
		for _, k := range t.Keys {
			m.Set(k, sampleOf(t.Vals[k], depth+1))
		}
		return m
	case []any:
		n := min(len(t), sampleMaxArray)
		out := make([]any, n)
		for i := 0; i < n; i++ {
			out[i] = sampleOf(t[i], depth+1)
		}
		return out
	case string:
		if utf8.RuneCountInString(t) > sampleMaxString {
			return string([]rune(t)[:sampleMaxString]) + "…"
		}
	}
	return v
}
