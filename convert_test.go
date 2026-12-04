package main

import (
	"strings"
	"testing"
)

const people = `[
 {"name":"Anna","alter":34,"aktiv":true,"adresse":{"ort":"Graz","plz":"8010"},"tags":["a","b"]},
 {"name":"Lukas \"Luki\"","alter":28.5,"aktiv":false,"adresse":{"ort":"Wien"},"extra":null}
]`

func mustDecode(t *testing.T, s string) []any {
	t.Helper()
	v, err := decodeStream(s, true)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func out(t *testing.T, input, format string, opt Options) string {
	t.Helper()
	s, err := render(mustDecode(t, input), format, opt)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestJSONKeepsOrderAndNumbers(t *testing.T) {
	got := out(t, `{"z":1,"a":12345678901234567890123,"m":1.50}`, "json-compact", Options{})
	want := `{"z":1,"a":12345678901234567890123,"m":1.50}` + "\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestJSONPretty(t *testing.T) {
	got := out(t, `{"a":[1,{"b":"<x>"}],"e":{}}`, "json", Options{})
	want := "{\n  \"a\": [\n    1,\n    {\n      \"b\": \"<x>\"\n    }\n  ],\n  \"e\": {}\n}\n"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestJSONLinesSplitsArray(t *testing.T) {
	got := out(t, `[{"a":1},{"a":2}]`, "jsonl", Options{})
	if got != "{\"a\":1}\n{\"a\":2}\n" {
		t.Fatalf("got %q", got)
	}
}

func TestCSV(t *testing.T) {
	got := out(t, people, "csv", Options{})
	want := "name,alter,aktiv,adresse.ort,adresse.plz,tags,extra\n" +
		"Anna,34,true,Graz,8010,\"[\"\"a\"\",\"\"b\"\"]\",\n" +
		"\"Lukas \"\"Luki\"\"\",28.5,false,Wien,,,\n"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestCSVSemicolonNoFlatten(t *testing.T) {
	f := false
	got := out(t, `[{"a":{"b":1},"c":"x;y"}]`, "csv", Options{Delimiter: ";", Flatten: &f})
	want := "a;c\n\"{\"\"b\"\":1}\";\"x;y\"\n"
	if got != want {
		t.Fatalf("got %q", got)
	}
}

func TestTSVArrayOfArrays(t *testing.T) {
	got := out(t, `[["a","b"],[1,2]]`, "csv", Options{Delimiter: "tab"})
	if got != "a\tb\n1\t2\n" {
		t.Fatalf("got %q", got)
	}
}

func TestMarkdown(t *testing.T) {
	got := out(t, `[{"x":"a|b","y":1},{"x":"z"}]`, "markdown", Options{})
	want := "| x | y |\n| --- | --- |\n| a\\|b | 1 |\n| z |  |\n"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestYAML(t *testing.T) {
	got := out(t, `{"name":"Anna","ja":"yes","zahl":"42","leer":"","liste":[1,{"a":true,"b":null}],"o":{},"tief":{"x":[[1,2]]}}`, "yaml", Options{})
	want := `name: Anna
ja: "yes"
zahl: "42"
leer: ""
liste:
  - 1
  - a: true
    b: null
o: {}
tief:
  x:
    - - 1
      - 2
`
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestXML(t *testing.T) {
	got := out(t, `{"@id":"7","name":"A&B","tags":["x","y"],"1st":null,"sub":{"#text":"t","@k":"v"}}`, "xml", Options{XMLRoot: "kunde"})
	want := `<?xml version="1.0" encoding="UTF-8"?>
<kunde id="7">
  <name>A&amp;B</name>
  <tags>x</tags>
  <tags>y</tags>
  <_1st/>
  <sub k="v">t</sub>
</kunde>
`
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestSQL(t *testing.T) {
	got := out(t, `[{"name":"O'Brien\\x","n":3,"ok":true,"z":null}]`, "sql", Options{SQLTable: "app.kunden", SQLDialect: "mysql"})
	want := "INSERT INTO `app`.`kunden` (`name`, `n`, `ok`, `z`) VALUES ('O''Brien\\\\x', 3, TRUE, NULL);\n"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	got = out(t, `[{"name":"O'Brien\\x"}]`, "sql", Options{})
	want = `INSERT INTO "daten" ("name") VALUES ('O''Brien\x');` + "\n"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestHTMLTable(t *testing.T) {
	got := out(t, `[{"a":"<b>"}]`, "html", Options{})
	if !strings.Contains(got, "<th>a</th>") || !strings.Contains(got, "<td>&lt;b&gt;</td>") {
		t.Fatalf("got\n%s", got)
	}
}

func TestTextRaw(t *testing.T) {
	got, _ := render([]any{"a\tb", 1, map[string]any{"k": "v"}}, "text", Options{})
	if got != "a\tb\n1\n{\"k\":\"v\"}\n" {
		t.Fatalf("got %q", got)
	}
}

func TestMultipleResultsBecomeArrayForTables(t *testing.T) {
	got, _ := render([]any{map[string]any{"a": 1}, map[string]any{"a": 2}}, "csv", Options{})
	if got != "a\n1\n2\n" {
		t.Fatalf("got %q", got)
	}
}

func TestSyntaxErrorPosition(t *testing.T) {
	_, err := decodeStream("{\n  \"a\": 1,\n  \"b\": x\n}", true)
	if err == nil || !strings.Contains(err.Error(), "Zeile 3") {
		t.Fatalf("err = %v", err)
	}
	_, err = decodeStream(`{"a":[1,2`, true)
	if err == nil || !strings.Contains(err.Error(), "unerwartetes Ende") {
		t.Fatalf("truncated input not detected: %v", err)
	}
}

func TestJSONLinesInput(t *testing.T) {
	v := mustDecode(t, "{\"a\":1}\n{\"a\":2}\n")
	if len(v) != 2 {
		t.Fatalf("got %d values", len(v))
	}
}

func TestGojqNumbers(t *testing.T) {
	v, _ := decodeStream(`[1, 2.5, 123456789012345678901234567890]`, false)
	arr := toGojq(v[0]).([]any)
	if _, ok := arr[0].(int); !ok {
		t.Errorf("1 → %T", arr[0])
	}
	if _, ok := arr[1].(float64); !ok {
		t.Errorf("2.5 → %T", arr[1])
	}
	if s, _ := numStr(arr[2]); s != "123456789012345678901234567890" {
		t.Errorf("bigint → %v", s)
	}
}

func TestSyntaxErrorPositionBothDecoders(t *testing.T) {
	for _, ord := range []bool{true, false} {
		_, err := decodeStream("[1,\n 2, x]", ord)
		if err == nil || !strings.Contains(err.Error(), "Zeile 2, Spalte 5") {
			t.Fatalf("ordered=%v: %v", ord, err)
		}
	}
}

func TestJSONErrorMessages(t *testing.T) {
	cases := []struct{ in, want string }{
		{`{"a":1,}`, "Zeile 1, Spalte 8: Objektschlüssel in Anführungszeichen erwartet, '}' gefunden"},
		{`[1,]`, "Zeile 1, Spalte 4: Wert erwartet, ']' gefunden"},
		{"{\"a\" 1}", "Zeile 1, Spalte 6: ':' nach dem Objektschlüssel erwartet, '1' gefunden"},
		{"[1 2]", "Zeile 1, Spalte 4: ',' oder ']' erwartet, '2' gefunden"},
		{"{\"a\":1}\n{\"b\":tru}", "Zeile 2, Spalte 9: ungültiger Wert – \"true\" erwartet"},
		{"[\"ä\", ü]", "Zeile 1, Spalte 7: Wert erwartet, 'ü' gefunden"},
		{"\"a\nb\"", "Zeile 1, Spalte 3: Steuerzeichen im String"},
		{"[1.]", "Zeile 1, Spalte 4: ungültige Zahl"},
		{"{'a':1}", "Zeile 1, Spalte 2: Objektschlüssel in Anführungszeichen erwartet, '\\'' gefunden"},
	}
	for _, c := range cases {
		for _, ord := range []bool{true, false} {
			_, err := decodeStream(c.in, ord)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%q (ordered=%v): got %v, want …%s…", c.in, ord, err, c.want)
			}
		}
	}
	if _, _, found := jsonErrorAt("{\"a\":[1,2,{\"b\":null}]} [true] \"x\" -1.5e+3"); found {
		t.Error("valid stream reported as invalid")
	}
}
