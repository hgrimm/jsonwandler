package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// OMap ist ein JSON-Objekt, das die Reihenfolge seiner Schlüssel behält.
// GJSON-Ergebnisse und die Eingabe behalten so ihre Feldreihenfolge
// (wichtig für Spaltenreihenfolge in CSV/Markdown/SQL).
type OMap struct {
	Keys []string
	Vals map[string]any
}

func newOMap() *OMap { return &OMap{Vals: map[string]any{}} }

// Set setzt einen Wert; neue Schlüssel werden hinten angehängt.
func (m *OMap) Set(k string, v any) {
	if _, ok := m.Vals[k]; !ok {
		m.Keys = append(m.Keys, k)
	}
	m.Vals[k] = v
}

// decodeStream liest alle JSON-Werte aus input – auch mehrere Dokumente
// hintereinander (JSON Lines / NDJSON). Mit ordered=true entstehen *OMap,
// sonst map[string]any. Zahlen bleiben json.Number.
func decodeStream(input string, ordered bool) ([]any, error) {
	dec := json.NewDecoder(strings.NewReader(input))
	dec.UseNumber()
	var out []any
	for {
		var v any
		var err error
		if ordered {
			v, err = decodeOrdered(dec, true)
		} else {
			err = dec.Decode(&v)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, syntaxErr(input, err)
		}
		out = append(out, v)
	}
	return out, nil
}

func decodeOrdered(dec *json.Decoder, top bool) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		if err == io.EOF && !top {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	d, ok := tok.(json.Delim)
	if !ok {
		return tok, nil // string, json.Number, bool, nil
	}
	switch d {
	case '{':
		m := newOMap()
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, eofToUnexpected(err)
			}
			k, ok := kt.(string)
			if !ok {
				return nil, fmt.Errorf("Objektschlüssel erwartet, %v gefunden", kt)
			}
			v, err := decodeOrdered(dec, false)
			if err != nil {
				return nil, err
			}
			m.Set(k, v)
		}
		if _, err := dec.Token(); err != nil {
			return nil, eofToUnexpected(err)
		}
		return m, nil
	case '[':
		arr := []any{}
		for dec.More() {
			v, err := decodeOrdered(dec, false)
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		if _, err := dec.Token(); err != nil {
			return nil, eofToUnexpected(err)
		}
		return arr, nil
	}
	return nil, fmt.Errorf("unerwartetes Zeichen %q", rune(d))
}

func eofToUnexpected(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// syntaxErr liefert eine Fehlermeldung mit Zeile und Spalte. Die Position
// ermittelt jsonErrorAt selbst, weil sich encoding/json je nach Go-Version
// (Offsets, Fehlertypen am Eingabeende) unterschiedlich verhält.
func syntaxErr(input string, err error) error {
	if pos, msg, found := jsonErrorAt(input); found {
		line, col := lineCol(input, pos)
		return fmt.Errorf("Ungültiges JSON in Zeile %d, Spalte %d: %s", line, col, msg)
	}
	return fmt.Errorf("Ungültiges JSON: %v", err)
}

func lineCol(s string, off int) (int, int) {
	if off > len(s) {
		off = len(s)
	}
	if off < 0 {
		off = 0
	}
	head := s[:off]
	line := strings.Count(head, "\n") + 1
	last := strings.LastIndexByte(head, '\n')
	col := utf8.RuneCountInString(head[last+1:]) + 1
	return line, col
}

// toGojq wandelt json.Number in die Zahlentypen um, die gojq erwartet
// (int, float64, *big.Int).
func toGojq(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			t[k] = toGojq(x)
		}
		return t
	case []any:
		for i, x := range t {
			t[i] = toGojq(x)
		}
		return t
	case json.Number:
		return parseNumber(string(t))
	}
	return v
}

func parseNumber(s string) any {
	if !strings.ContainsAny(s, ".eE") {
		if i, err := strconv.ParseInt(s, 10, 64); err == nil && int64(int(i)) == i {
			return int(i)
		}
		if b, ok := new(big.Int).SetString(s, 10); ok {
			return b
		}
	}
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

// ordered bringt beliebige Werte (z. B. gojq-Ergebnisse mit map[string]any)
// in die geordnete Darstellung. Unsortierte Maps werden alphabetisch sortiert.
func ordered(v any) any {
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		m := &OMap{Keys: keys, Vals: make(map[string]any, len(t))}
		for _, k := range keys {
			m.Vals[k] = ordered(t[k])
		}
		return m
	case *OMap:
		for _, k := range t.Keys {
			t.Vals[k] = ordered(t.Vals[k])
		}
		return t
	case []any:
		for i, x := range t {
			t[i] = ordered(x)
		}
		return t
	}
	return v
}

// numStr formatiert alle vorkommenden Zahlentypen als JSON-Zahl.
func numStr(v any) (string, bool) {
	switch t := v.(type) {
	case json.Number:
		return t.String(), true
	case int:
		return strconv.Itoa(t), true
	case int64:
		return strconv.FormatInt(t, 10), true
	case *big.Int:
		return t.String(), true
	case float64:
		switch {
		case math.IsNaN(t):
			return "null", true
		case math.IsInf(t, 1):
			return "1.7976931348623157e+308", true
		case math.IsInf(t, -1):
			return "-1.7976931348623157e+308", true
		}
		b, _ := json.Marshal(t)
		return string(b), true
	}
	return "", false
}
