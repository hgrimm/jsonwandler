//go:build !stub

package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Diese Tests brauchen die echten Bibliotheken gojq und gjson.

func filterOut(t *testing.T, mode, input, filter, format string) string {
	t.Helper()
	res, _, err := runFilter(context.Background(), Request{Mode: mode, Input: input, Filter: filter})
	if err != nil {
		t.Fatalf("%s %q: %v", mode, filter, err)
	}
	s, err := render(res, format, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestJQ(t *testing.T) {
	got := filterOut(t, "jq", people, `map(select(.aktiv)) | .[] | {name, ort: .adresse.ort}`, "json-compact")
	if got != `{"name":"Anna","ort":"Graz"}`+"\n" {
		t.Fatalf("got %q", got)
	}
	got = filterOut(t, "jq", people, `.[].name`, "text")
	if got != "Anna\nLukas \"Luki\"\n" {
		t.Fatalf("got %q", got)
	}
}

func TestJQStreamAndSlurp(t *testing.T) {
	in := "{\"n\":1}\n{\"n\":2}\n"
	if got := filterOut(t, "jq", in, ".n", "text"); got != "1\n2\n" {
		t.Fatalf("stream: %q", got)
	}
	res, _, err := runFilter(context.Background(), Request{Mode: "jq", Input: in, Filter: "map(.n) | add", Slurp: true})
	if err != nil || len(res) != 1 {
		t.Fatalf("slurp: %v %v", res, err)
	}
	if s, _ := render(res, "text", Options{}); s != "3\n" {
		t.Fatalf("slurp: %q", s)
	}
}

func TestJQNoInput(t *testing.T) {
	if got := filterOut(t, "jq", "", `{a: 1}`, "json-compact"); got != `{"a":1}`+"\n" {
		t.Fatalf("got %q", got)
	}
}

func TestJQEnvHidden(t *testing.T) {
	t.Setenv("JW_GEHEIM", "x")
	if got := filterOut(t, "jq", "", `$ENV.JW_GEHEIM`, "json-compact"); got != "null\n" {
		t.Fatalf("env leaked: %q", got)
	}
}

func TestJQErrors(t *testing.T) {
	_, _, err := runFilter(context.Background(), Request{Mode: "jq", Input: "{}", Filter: ".a | }"})
	if err == nil || !strings.Contains(err.Error(), "Syntaxfehler") {
		t.Fatalf("parse error: %v", err)
	}
	_, _, err = runFilter(context.Background(), Request{Mode: "jq", Input: `{"a":"x"}`, Filter: ".a + 1"})
	if err == nil || !strings.Contains(err.Error(), "Laufzeitfehler") {
		t.Fatalf("runtime error: %v", err)
	}
}

func TestJQTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, _, err := runFilter(ctx, Request{Mode: "jq", Input: "null", Filter: "def f: f; f"})
	if err == nil {
		t.Fatal("expected timeout")
	}
}

func TestGJSON(t *testing.T) {
	if got := filterOut(t, "gjson", people, `#.name`, "json-compact"); got != `["Anna","Lukas \"Luki\""]`+"\n" {
		t.Fatalf("got %q", got)
	}
	if got := filterOut(t, "gjson", people, `#(aktiv==true)#.adresse`, "json-compact"); got != `[{"ort":"Graz","plz":"8010"}]`+"\n" {
		t.Fatalf("got %q", got)
	}
	if got := filterOut(t, "gjson", people, `#`, "text"); got != "2\n" {
		t.Fatalf("got %q", got)
	}
	// Reihenfolge der Felder bleibt erhalten
	if got := filterOut(t, "gjson", `{"z":1,"a":2}`, `@this`, "csv"); got != "z,a\n1,2\n" {
		t.Fatalf("got %q", got)
	}
}

func TestGJSONUniq(t *testing.T) {
	in := `[{"t":["a","b"]},{"t":["b","c",1]},{"t":[1,"a",{"x":1},{"x":1}]}]`
	if got := filterOut(t, "gjson", in, `#.t|@flatten|@uniq`, "json-compact"); got != `["a","b","c",1,{"x":1}]`+"\n" {
		t.Fatalf("got %q", got)
	}
	if got := filterOut(t, "gjson", `[]`, `@uniq`, "json-compact"); got != "[]\n" {
		t.Fatalf("empty: got %q", got)
	}
}

func TestGJSONLines(t *testing.T) {
	in := "{\"n\":\"a\"}\n{\"n\":\"b\"}\n"
	if got := filterOut(t, "gjson", in, `..#.n`, "json-compact"); got != `["a","b"]`+"\n" {
		t.Fatalf("got %q", got)
	}
	_, _, err := runFilter(context.Background(), Request{Mode: "gjson", Input: in, Filter: "n"})
	if err == nil || !strings.Contains(err.Error(), "'..'") {
		t.Fatalf("expected JSON-Lines hint, got %v", err)
	}
}

func TestGJSONMissing(t *testing.T) {
	res, warn, err := runFilter(context.Background(), Request{Mode: "gjson", Input: people, Filter: "gibtsnicht"})
	if err != nil || len(res) != 0 || warn == "" {
		t.Fatalf("res=%v warn=%q err=%v", res, warn, err)
	}
}
