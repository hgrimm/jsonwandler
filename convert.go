package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"strconv"
	"strings"
	"unicode"
)

// Options steuert die Ausgabeformate.
type Options struct {
	Header     *bool  `json:"header"`     // CSV/HTML: Kopfzeile (Standard: ja)
	Flatten    *bool  `json:"flatten"`    // Tabellen: verschachtelte Objekte als a.b-Spalten (Standard: ja)
	Delimiter  string `json:"delimiter"`  // CSV: "," ";" "tab" "|"
	XMLRoot    string `json:"xmlRoot"`    // XML: Wurzelelement
	XMLItem    string `json:"xmlItem"`    // XML: Element für Array-Einträge
	SQLTable   string `json:"sqlTable"`   // SQL: Tabellenname
	SQLDialect string `json:"sqlDialect"` // SQL: "postgres" oder "mysql"
	Indent     int    `json:"indent"`     // JSON: Einrückung (Standard 2)
}

func (o Options) header() bool  { return o.Header == nil || *o.Header }
func (o Options) flatten() bool { return o.Flatten == nil || *o.Flatten }

func (o Options) delim() rune {
	switch o.Delimiter {
	case "", ",":
		return ','
	case "tab", "\t", "\\t":
		return '\t'
	}
	r := []rune(o.Delimiter)[0]
	if r == '"' || r == '\r' || r == '\n' || r == unicode.ReplacementChar {
		return ','
	}
	return r
}

// Format beschreibt ein Ausgabeformat.
type Format struct {
	Ext  string
	Mime string
}

var formats = map[string]Format{
	"json":         {".json", "application/json"},
	"json-compact": {".json", "application/json"},
	"jsonl":        {".jsonl", "application/x-ndjson"},
	"yaml":         {".yaml", "application/yaml"},
	"xml":          {".xml", "application/xml"},
	"csv":          {".csv", "text/csv"},
	"markdown":     {".md", "text/markdown"},
	"html":         {".html", "text/html"},
	"sql":          {".sql", "application/sql"},
	"text":         {".txt", "text/plain"},
}

// render wandelt die Filterergebnisse in das Zielformat um.
// JSON, JSON Lines und Text behandeln mehrere Ergebnisse als Strom (wie jq);
// alle anderen Formate fassen mehrere Ergebnisse zu einem Array zusammen.
func render(results []any, format string, opt Options) (string, error) {
	for i, r := range results {
		results[i] = ordered(r)
	}
	if len(results) == 0 {
		return "", nil
	}
	indent := "  "
	if opt.Indent > 0 && opt.Indent <= 8 {
		indent = strings.Repeat(" ", opt.Indent)
	}

	switch format {
	case "json", "":
		return joinEach(results, func(v any) string { return toJSON(v, indent) }), nil
	case "json-compact":
		return joinEach(results, func(v any) string { return toJSON(v, "") }), nil
	case "jsonl":
		items := results
		if len(results) == 1 {
			if arr, ok := results[0].([]any); ok {
				items = arr
			}
		}
		return joinEach(items, func(v any) string { return toJSON(v, "") }), nil
	case "text":
		return joinEach(results, rawString), nil
	}

	var v any = results
	if len(results) == 1 {
		v = results[0]
	}
	switch format {
	case "yaml":
		return toYAML(v), nil
	case "xml":
		return toXML(v, opt.XMLRoot, opt.XMLItem), nil
	case "csv":
		return toCSV(toTable(v, opt.flatten()), opt.delim(), opt.header())
	case "markdown":
		return toMarkdown(toTable(v, opt.flatten())), nil
	case "html":
		return toHTMLTable(toTable(v, opt.flatten()), opt.header()), nil
	case "sql":
		return toSQL(toTable(v, opt.flatten()), opt.SQLTable, opt.SQLDialect), nil
	}
	return "", fmt.Errorf("unbekanntes Format %q", format)
}

func joinEach(vals []any, f func(any) string) string {
	var b strings.Builder
	for _, v := range vals {
		b.WriteString(f(v))
		b.WriteByte('\n')
	}
	return b.String()
}

// rawString entspricht jq -r: Strings ohne Anführungszeichen, alles andere als kompaktes JSON.
func rawString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return toJSON(v, "")
}

// ---------- JSON ----------

func toJSON(v any, indent string) string {
	var b strings.Builder
	writeJSON(&b, v, indent, 0)
	return b.String()
}

func writeJSON(b *strings.Builder, v any, indent string, level int) {
	switch t := v.(type) {
	case *OMap:
		if len(t.Keys) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteByte('{')
		for i, k := range t.Keys {
			if i > 0 {
				b.WriteByte(',')
			}
			jsonNewline(b, indent, level+1)
			b.WriteString(quoteJSON(k))
			b.WriteByte(':')
			if indent != "" {
				b.WriteByte(' ')
			}
			writeJSON(b, t.Vals[k], indent, level+1)
		}
		jsonNewline(b, indent, level)
		b.WriteByte('}')
	case []any:
		if len(t) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, x := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			jsonNewline(b, indent, level+1)
			writeJSON(b, x, indent, level+1)
		}
		jsonNewline(b, indent, level)
		b.WriteByte(']')
	case map[string]any:
		writeJSON(b, ordered(t), indent, level)
	default:
		b.WriteString(scalarJSON(t))
	}
}

func jsonNewline(b *strings.Builder, indent string, level int) {
	if indent == "" {
		return
	}
	b.WriteByte('\n')
	for i := 0; i < level; i++ {
		b.WriteString(indent)
	}
}

func scalarJSON(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(t)
	case string:
		return quoteJSON(t)
	}
	if s, ok := numStr(v); ok {
		return s
	}
	bs, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	return string(bs)
}

func quoteJSON(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(buf.String(), "\n")
}

// ---------- YAML ----------

func toYAML(v any) string {
	if isNonEmptyColl(v) {
		return yamlBlock(v, 0)
	}
	return yamlScalar(v) + "\n"
}

func isNonEmptyColl(v any) bool {
	switch t := v.(type) {
	case *OMap:
		return len(t.Keys) > 0
	case []any:
		return len(t) > 0
	}
	return false
}

func yamlBlock(v any, ind int) string {
	var b strings.Builder
	pad := strings.Repeat(" ", ind)
	switch t := v.(type) {
	case *OMap:
		for _, k := range t.Keys {
			val := t.Vals[k]
			b.WriteString(pad + yamlString(k) + ":")
			if isNonEmptyColl(val) {
				b.WriteByte('\n')
				b.WriteString(yamlBlock(val, ind+2))
			} else {
				b.WriteString(" " + yamlScalar(val) + "\n")
			}
		}
	case []any:
		for _, item := range t {
			if isNonEmptyColl(item) {
				sub := yamlBlock(item, ind+2)
				b.WriteString(pad + "- " + sub[ind+2:])
			} else {
				b.WriteString(pad + "- " + yamlScalar(item) + "\n")
			}
		}
	}
	return b.String()
}

func yamlScalar(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(t)
	case string:
		return yamlString(t)
	case *OMap:
		return "{}"
	case []any:
		return "[]"
	}
	if s, ok := numStr(v); ok {
		if s == "null" {
			return ".nan"
		}
		return s
	}
	return quoteJSON(fmt.Sprint(v))
}

// yamlString gibt einfache Strings unquotiert aus, alles Mehrdeutige in
// doppelten Anführungszeichen (JSON-Escaping ist gültiges YAML).
func yamlString(s string) string {
	if yamlPlainOK(s) {
		return s
	}
	return quoteJSON(s)
}

func yamlPlainOK(s string) bool {
	if s == "" || strings.TrimSpace(s) != s {
		return false
	}
	switch strings.ToLower(s) {
	case "true", "false", "yes", "no", "on", "off", "null", "y", "n", "~":
		return false
	}
	for i, r := range s {
		if unicode.IsLetter(r) || r == '_' {
			continue
		}
		if i == 0 {
			return false
		}
		if unicode.IsDigit(r) || strings.ContainsRune(" -./@()+,", r) {
			continue
		}
		return false
	}
	return true
}

// ---------- XML ----------

// toXML: Objektschlüssel werden Elemente, Arrays unter einem Schlüssel werden
// zu wiederholten Elementen. Schlüssel "@name" werden Attribute, "#text" Textinhalt.
func toXML(v any, root, item string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	xmlElem(&b, xmlName(root, "root"), v, 0, xmlName(item, "item"))
	return b.String()
}

func xmlElem(b *strings.Builder, name string, v any, level int, item string) {
	pad := strings.Repeat("  ", level)
	switch t := v.(type) {
	case *OMap:
		var attrs strings.Builder
		var text *string
		var children []string
		for _, k := range t.Keys {
			val := t.Vals[k]
			if len(k) > 1 && k[0] == '@' && !isColl(val) {
				attrs.WriteString(" " + xmlName(k[1:], "attr") + `="` + xmlEsc(cellString(val)) + `"`)
				continue
			}
			if k == "#text" && !isColl(val) {
				s := cellString(val)
				text = &s
				continue
			}
			children = append(children, k)
		}
		if len(children) == 0 {
			if text != nil {
				b.WriteString(pad + "<" + name + attrs.String() + ">" + xmlEsc(*text) + "</" + name + ">\n")
			} else {
				b.WriteString(pad + "<" + name + attrs.String() + "/>\n")
			}
			return
		}
		b.WriteString(pad + "<" + name + attrs.String() + ">\n")
		if text != nil {
			b.WriteString(pad + "  " + xmlEsc(*text) + "\n")
		}
		for _, k := range children {
			n := xmlName(k, "_")
			if arr, ok := t.Vals[k].([]any); ok {
				if len(arr) == 0 {
					b.WriteString(pad + "  <" + n + "/>\n")
				}
				for _, e := range arr {
					xmlElem(b, n, e, level+1, item)
				}
				continue
			}
			xmlElem(b, n, t.Vals[k], level+1, item)
		}
		b.WriteString(pad + "</" + name + ">\n")
	case []any:
		if len(t) == 0 {
			b.WriteString(pad + "<" + name + "/>\n")
			return
		}
		b.WriteString(pad + "<" + name + ">\n")
		for _, e := range t {
			xmlElem(b, item, e, level+1, item)
		}
		b.WriteString(pad + "</" + name + ">\n")
	case nil:
		b.WriteString(pad + "<" + name + "/>\n")
	default:
		b.WriteString(pad + "<" + name + ">" + xmlEsc(cellString(t)) + "</" + name + ">\n")
	}
}

func isColl(v any) bool {
	switch v.(type) {
	case *OMap, []any, map[string]any:
		return true
	}
	return false
}

// xmlName macht aus beliebigen Schlüsseln gültige XML-Elementnamen.
func xmlName(s, fallback string) string {
	var b strings.Builder
	for i, r := range s {
		switch {
		case unicode.IsLetter(r) || r == '_':
			b.WriteRune(r)
		case unicode.IsDigit(r) || r == '-' || r == '.':
			if i == 0 {
				b.WriteByte('_')
			}
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return fallback
	}
	return b.String()
}

func xmlEsc(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// ---------- Tabellen (CSV, Markdown, HTML, SQL) ----------

type table struct {
	cols   []string
	rows   [][]any // nur Skalare; Verschachteltes ist bereits JSON-Text
	header bool    // false bei Array von Arrays (keine Spaltennamen vorhanden)
}

// toTable leitet aus beliebigem JSON eine Tabelle ab:
//   - Array von Objekten → eine Zeile pro Objekt, Spalten = Vereinigung aller Schlüssel
//   - Array von Arrays   → Zeilen ohne Kopfzeile
//   - einzelnes Objekt   → eine Zeile
//   - sonst              → eine Spalte "value"
func toTable(v any, flatten bool) table {
	switch t := v.(type) {
	case []any:
		if len(t) == 0 {
			return table{header: true}
		}
		allObj, allArr := true, true
		for _, e := range t {
			_, o := e.(*OMap)
			_, a := e.([]any)
			allObj = allObj && o
			allArr = allArr && a
		}
		switch {
		case allObj:
			cols := newOMap()
			flat := make([]*OMap, len(t))
			for i, e := range t {
				f := newOMap()
				flattenInto(f, "", e, flatten)
				flat[i] = f
				for _, k := range f.Keys {
					cols.Set(k, nil)
				}
			}
			rows := make([][]any, len(flat))
			for i, f := range flat {
				row := make([]any, len(cols.Keys))
				for j, c := range cols.Keys {
					row[j] = f.Vals[c]
				}
				rows[i] = row
			}
			return table{cols: cols.Keys, rows: rows, header: true}
		case allArr:
			width := 0
			for _, e := range t {
				width = max(width, len(e.([]any)))
			}
			cols := make([]string, width)
			for i := range cols {
				cols[i] = "col" + strconv.Itoa(i+1)
			}
			rows := make([][]any, len(t))
			for i, e := range t {
				row := make([]any, width)
				for j, x := range e.([]any) {
					row[j] = cellValue(x)
				}
				rows[i] = row
			}
			return table{cols: cols, rows: rows, header: false}
		default:
			rows := make([][]any, len(t))
			for i, e := range t {
				rows[i] = []any{cellValue(e)}
			}
			return table{cols: []string{"value"}, rows: rows, header: true}
		}
	case *OMap:
		f := newOMap()
		flattenInto(f, "", t, flatten)
		row := make([]any, len(f.Keys))
		for i, k := range f.Keys {
			row[i] = f.Vals[k]
		}
		return table{cols: f.Keys, rows: [][]any{row}, header: true}
	}
	return table{cols: []string{"value"}, rows: [][]any{{cellValue(v)}}, header: true}
}

func flattenInto(out *OMap, prefix string, v any, deep bool) {
	m, ok := v.(*OMap)
	if !ok || (prefix != "" && (!deep || len(m.Keys) == 0)) {
		out.Set(prefix, cellValue(v))
		return
	}
	for _, k := range m.Keys {
		key := k
		if prefix != "" {
			key = prefix + "." + k
		}
		flattenInto(out, key, m.Vals[k], deep)
	}
}

// cellValue lässt Skalare unverändert und macht aus Objekten/Arrays kompaktes JSON.
func cellValue(v any) any {
	if isColl(v) {
		return toJSON(v, "")
	}
	return v
}

func cellString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	}
	if s, ok := numStr(v); ok {
		return s
	}
	return toJSON(v, "")
}

func toCSV(t table, delim rune, header bool) (string, error) {
	var b strings.Builder
	w := csv.NewWriter(&b)
	w.Comma = delim
	if header && t.header && len(t.cols) > 0 {
		if err := w.Write(t.cols); err != nil {
			return "", err
		}
	}
	rec := make([]string, len(t.cols))
	for _, row := range t.rows {
		for i, c := range row {
			rec[i] = cellString(c)
		}
		if err := w.Write(rec[:len(row)]); err != nil {
			return "", err
		}
	}
	w.Flush()
	return b.String(), w.Error()
}

func toMarkdown(t table) string {
	cols, rows := t.cols, t.rows
	if !t.header {
		if len(rows) == 0 {
			return ""
		}
		cols = make([]string, len(rows[0]))
		for i, c := range rows[0] {
			cols[i] = cellString(c)
		}
		rows = rows[1:]
	}
	if len(cols) == 0 {
		return ""
	}
	esc := func(s string) string {
		s = strings.ReplaceAll(s, "\r", "")
		s = strings.ReplaceAll(s, "|", `\|`)
		return strings.ReplaceAll(s, "\n", "<br>")
	}
	var b strings.Builder
	b.WriteString("|")
	for _, c := range cols {
		b.WriteString(" " + esc(c) + " |")
	}
	b.WriteString("\n|")
	for range cols {
		b.WriteString(" --- |")
	}
	b.WriteString("\n")
	for _, row := range rows {
		b.WriteString("|")
		for _, c := range row {
			b.WriteString(" " + esc(cellString(c)) + " |")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func toHTMLTable(t table, header bool) string {
	var b strings.Builder
	b.WriteString("<table>\n")
	if header && t.header && len(t.cols) > 0 {
		b.WriteString("  <thead>\n    <tr>")
		for _, c := range t.cols {
			b.WriteString("<th>" + html.EscapeString(c) + "</th>")
		}
		b.WriteString("</tr>\n  </thead>\n")
	}
	b.WriteString("  <tbody>\n")
	for _, row := range t.rows {
		b.WriteString("    <tr>")
		for _, c := range row {
			b.WriteString("<td>" + html.EscapeString(cellString(c)) + "</td>")
		}
		b.WriteString("</tr>\n")
	}
	b.WriteString("  </tbody>\n</table>\n")
	return b.String()
}

func toSQL(t table, tableName, dialect string) string {
	if strings.TrimSpace(tableName) == "" {
		tableName = "daten"
	}
	mysql := strings.EqualFold(dialect, "mysql") || strings.EqualFold(dialect, "mariadb")
	ident := func(s string) string {
		if mysql {
			return "`" + strings.ReplaceAll(s, "`", "``") + "`"
		}
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	parts := strings.Split(tableName, ".")
	for i, p := range parts {
		parts[i] = ident(p)
	}
	tbl := strings.Join(parts, ".")

	quotedCols := make([]string, len(t.cols))
	for i, c := range t.cols {
		quotedCols[i] = ident(c)
	}
	colList := strings.Join(quotedCols, ", ")

	var b strings.Builder
	for _, row := range t.rows {
		vals := make([]string, len(row))
		for i, c := range row {
			vals[i] = sqlLiteral(c, mysql)
		}
		fmt.Fprintf(&b, "INSERT INTO %s (%s) VALUES (%s);\n", tbl, colList, strings.Join(vals, ", "))
	}
	return b.String()
}

func sqlLiteral(v any, mysql bool) string {
	switch t := v.(type) {
	case nil:
		return "NULL"
	case bool:
		if t {
			return "TRUE"
		}
		return "FALSE"
	case string:
		s := strings.ReplaceAll(t, "'", "''")
		if mysql {
			s = strings.ReplaceAll(s, `\`, `\\`)
		}
		return "'" + s + "'"
	}
	if s, ok := numStr(v); ok {
		if s == "null" {
			return "NULL"
		}
		return s
	}
	return sqlLiteral(cellString(v), mysql)
}
