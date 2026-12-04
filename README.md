# JSON-Wandler

**JSON filtern und umwandeln im Browser, mit jq- oder GJSON-Syntax und auf Wunsch mit KI-Filtervorschlägen.**

JSON-Wandler ist eine kleine Web-App in Go. JSON kommt per Drag-and-Drop oder Copy-and-Paste hinein,
wird mit einem jq-Programm oder einem GJSON-Pfad gefiltert und geht als JSON, CSV, YAML, XML, Markdown,
HTML oder SQL wieder hinaus. Ausgeliefert wird ein einzelnes Binary mit eingebetteter Oberfläche,
ohne Datenbank und ohne Node.js.

![Hauptansicht: jq-Filter, Eingabe links, CSV-Ausgabe rechts](docs/screenshots/hauptansicht.png)

## Funktionen

- **Zwei Filtersyntaxen:** [jq](https://jqlang.org/manual/) über [gojq](https://github.com/itchyny/gojq) und [GJSON](https://github.com/tidwall/gjson/blob/master/SYNTAX.md), inklusive eigenem Modifier `@uniq`
- **Zehn Ausgabeformate:** JSON (formatiert/kompakt), JSON Lines, CSV/TSV, Markdown-Tabelle, HTML-Tabelle, SQL INSERT, YAML, XML, Text (wie `jq -r`)
- **Daten hinein:** Datei ins Fenster ziehen, Strg/⌘+V, Datei öffnen oder abtippen. Mehrere Dateien werden zu einem Array zusammengefasst, JSON Lines werden erkannt.
- **Daten heraus:** Kopieren, Herunterladen oder die Ergebnisdatei direkt auf den Desktop ziehen. „→ Eingabe“ verkettet Filter.
- **Live-Vorschau** mit Ergebnisanzahl und Laufzeit; Fehler mit Zeile und Spalte
- **KI-Filtervorschläge:** Beschreibung in Alltagssprache eingeben, Vorschläge erhalten. Jeder Vorschlag wird lokal gegen die Daten geprüft. Unterstützt Anthropic, OpenAI, Google Gemini sowie OpenAI-kompatible Endpunkte (Ollama, LM Studio, Mistral …).
- **Hell- und Dunkelmodus** nach Systemeinstellung, Zustand bleibt im Browser erhalten
- **Schlank:** Go-Standardbibliothek plus gojq und gjson, Vanilla JS, keine Build-Kette fürs Frontend

## Schnellstart

Voraussetzung: Go 1.24 oder neuer.

```sh
git clone <repository-url> jsonwandler
cd jsonwandler
go mod tidy                 # lädt gojq und gjson
go test ./...
go build -o jsonwandler .
./jsonwandler               # → http://127.0.0.1:8080
```

Cross-Compile, z. B. für einen Linux-Server:

```sh
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o jsonwandler .
```

## Bedienung

### Daten hinein und heraus

| Richtung | Möglichkeiten |
|----------|---------------|
| Eingabe  | Datei(en) irgendwo ins Fenster ziehen · Strg/⌘+V, auch ohne vorher ein Feld anzuklicken, auch für kopierte Dateien · „Einfügen“ · „Datei öffnen…“ · markierten Text hineinziehen · „Beispieldaten laden“ |
| Ausgabe  | „Kopieren“ · „Herunterladen“ (Dateiname leitet sich von der Eingabe ab) · Datei-Chip `⇲ name.ext` herausziehen: in Chrome/Edge entsteht eine Datei, in Editoren landet der Text · „→ Eingabe“ zum Verketten |

![Datei per Drag-and-Drop ablegen](docs/screenshots/datei-ablegen.png)

Mehrere gültige JSON-Dateien werden zu einem Array zusammengefasst. Andere werden als Wertestrom (JSON Lines) aneinandergehängt.

### Filter

| Modus | Syntax | Besonderheiten |
|-------|--------|----------------|
| **jq** | [jq-Handbuch](https://jqlang.org/manual/) | Wertestrom wie jq. *Slurp* entspricht `jq -s`, leere Eingabe entspricht `jq -n`. `$ENV`/`env` sind absichtlich leer. Objektschlüssel werden alphabetisch sortiert ausgegeben (Verhalten von gojq). |
| **GJSON** | [GJSON-Syntax](https://github.com/tidwall/gjson/blob/master/SYNTAX.md) | Leerer Pfad liefert das ganze Dokument. Die Feldreihenfolge bleibt erhalten. JSON Lines mit `..`-Präfix (`..#.name`). `@uniq` entfernt doppelte Array-Elemente (`#.tags\|@flatten\|@uniq`). |

Strg/⌘+Enter wandelt um. Mit „Live“ geschieht das bei jeder Änderung. Unter der Filterzeile stehen anklickbare Beispiele.

### Ausgabeformate

| Format | Verhalten |
|--------|-----------|
| JSON, JSON kompakt | Mehrere Ergebnisse untereinander, wie bei jq |
| JSON Lines | Ein Array wird auf eine Zeile pro Element verteilt |
| CSV / TSV | Trennzeichen `,` `;` (Excel DE/AT) Tab `\|`. Ein Array von Objekten ergibt eine Zeile pro Objekt; die Spalten sind die Vereinigung aller Schlüssel. Verschachtelte Objekte werden zu `a.b`-Spalten, Arrays zu JSON-Text. |
| Markdown-, HTML-Tabelle | Gleiche Tabellenlogik wie CSV |
| SQL INSERT | PostgreSQL (`"ident"`) oder MariaDB/MySQL (`` `ident` ``), `schema.tabelle` möglich |
| YAML | Block-Stil; mehrdeutige Strings (`yes`, `"42"` …) werden quotiert |
| XML | Schlüssel werden Elemente, Arrays wiederholte Elemente, `@attr` wird Attribut, `#text` wird Textinhalt; Wurzel- und Eintragsname einstellbar |
| Text | Wie `jq -r`: Strings ohne Anführungszeichen |

Außer bei JSON, JSON Lines und Text werden mehrere Ergebnisse zu einem Array zusammengefasst.

![Dunkelmodus: GJSON-Pfad mit XML-Ausgabe](docs/screenshots/dunkelmodus-gjson-xml.png)

## KI-Filtervorschläge

**✨ KI** öffnet eine Leiste für eine Beschreibung in Alltagssprache. Die App fragt das konfigurierte Modell nach
Filtern in der gerade gewählten Syntax und **führt jeden Vorschlag sofort lokal gegen die Eingabedaten aus**.
Jede Karte zeigt Erfolg oder Fehler, die Ergebnisanzahl und eine Vorschau. „Übernehmen“ setzt den Filter.
Scheitern alle Vorschläge, kann die App das Modell einmal mit den Fehlermeldungen nachbessern lassen.

![KI-Leiste mit drei geprüften Vorschlägen und Hinweis zur Datenübertragung](docs/screenshots/ki-vorschlaege.png)

### Einstellungen

Das Zahnrad (⚙) öffnet die KI-Einstellungen:

- **Anbieter:** Anthropic, OpenAI, Google Gemini oder ein OpenAI-kompatibler Endpunkt mit eigener Basis-URL
- **API-Token** je Anbieter, auf Wunsch nur bis zum Neuladen gespeichert
- **Modell:** Eingabefeld mit Vorschlägen. „Modelle laden“ holt die aktuelle Liste vom Anbieter und prüft dabei Token und Verbindung, ohne Tokens zu verbrauchen.
- **Globale Prompts** je Syntax (jq / GJSON), gesendet als System-Prompt. Das Antwortformat ergänzt die App selbst.
- **Datenumfang:** keine Daten, nur Struktur (Feldnamen und Typen, Standard) oder Auszug mit echten Werten; dazu maximale Zeichenzahl, Anzahl der Vorschläge und Nachbessern ein/aus

<p align="center"><img src="docs/screenshots/dialog-ki-einstellungen.png" width="620" alt="Dialog KI-Einstellungen"></p>

### Datenschutz und Transparenz

- Der Weg der Daten ist **Browser → JSON-Wandler-Server → KI-Anbieter**. Der Server speichert weder Tokens noch Prompts. Einstellungen liegen im `localStorage` des Browsers.
- Ein **Hinweis in der KI-Leiste** nennt jederzeit Empfänger, Modell und Datenumfang.
- Vor dem **ersten Senden an einen Anbieter** muss man bestätigen. Nach einer Ausweitung des Datenumfangs fragt die App erneut.
- **„Was wird gesendet?“** zeigt System-Prompt und Nachricht exakt so, wie sie übertragen würden, ohne etwas zu senden.
- Unter jeder Antwort stehen gesendete Zeichen, Tokens und Laufzeit.
- Mit einem lokalen Endpunkt (Ollama, LM Studio) verlassen die Daten den Rechner nicht.

<p align="center">
  <img src="docs/screenshots/dialog-bestaetigung.png" width="620" alt="Bestätigung vor dem ersten Senden"><br><br>
  <img src="docs/screenshots/dialog-was-wird-gesendet.png" width="620" alt="Vorschau der gesendeten Anfrage">
</p>

## Startoptionen

| Flag | Standard | Bedeutung |
|------|----------|-----------|
| `-addr` | `127.0.0.1:8080` | Listen-Adresse (`:8080` = alle Interfaces) |
| `-max-mb` | `50` | maximale Eingabegröße in MB |
| `-timeout` | `10s` | maximale Laufzeit eines Filters |
| `-ai` | `true` | KI-Vorschläge anbieten; `-ai=false` blendet sie komplett aus |
| `-ai-custom-url` | `auto` | eigene Basis-URLs (OpenAI-kompatibel) erlauben: `on`, `off`, `auto` = nur bei Bindung an localhost |
| `-ai-env-keys` | `false` | fehlende Tokens aus `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `GEMINI_API_KEY`/`GOOGLE_API_KEY`, `JSONWANDLER_COMPAT_API_KEY` nehmen |
| `-ai-timeout` | `120s` | Zeitlimit je KI-Anfrage |

## Betrieb im Netzwerk

Lokal genügt der Start ohne Optionen. Für mehrere Benutzer:

- **HTTPS davorschalten**, weil die API-Tokens mit jeder KI-Anfrage zum Server gehen. Beispiel mit [Caddy](https://caddyserver.com):

  ```caddyfile
  json.example.com {
      reverse_proxy 127.0.0.1:8080
  }
  ```

- **`-ai-custom-url=off` hinter einem Reverse Proxy explizit setzen.** Der Modus `auto` sieht nur die
  Bindung an localhost und würde eigene Basis-URLs sonst erlauben. Benutzer könnten so über den Server interne Adressen ansprechen (SSRF).
- Mit **`-ai-env-keys`** liegen die Tokens am Server statt im Browser jedes Benutzers.
- Mit **`-ai=false`** ist die KI-Funktion abgeschaltet, etwa wenn keine Daten an externe Anbieter gehen dürfen.

## HTTP-API

```sh
curl -s localhost:8080/api/convert -d '{
  "mode": "jq", "filter": ".[] | {name}", "format": "csv",
  "input": "[{\"name\":\"Anna\"}]",
  "options": {"delimiter": ";"}
}'
# → {"output":"name\nAnna\n","count":1,"ext":".csv","mime":"text/csv","ms":0.4}
```

| Endpunkt | Zweck |
|----------|-------|
| `POST /api/convert` | Filtern und umwandeln. Felder: `mode` (jq\|gjson), `filter`, `format` (json, json-compact, jsonl, csv, markdown, html, sql, yaml, xml, text), `slurp`, `options` (`header`, `flatten`, `delimiter`, `xmlRoot`, `xmlItem`, `sqlTable`, `sqlDialect`, `indent`) |
| `GET /api/ai/info` | KI verfügbar?, Standard-Prompts, serverseitige Tokens |
| `POST /api/ai/models` | Modellliste eines Anbieters (dient auch als Verbindungstest) |
| `POST /api/ai/suggest` | Vorschläge erzeugen und lokal prüfen; `"dryRun": true` liefert nur die Texte, die gesendet würden |
| `GET /api/health` | Lebenszeichen |

## Entwicklung

```sh
go test ./...      # Formate, Fehlerpositionen, jq/GJSON, KI mit simulierten Anbietern (ohne Netz)
go vet ./...
```

```
main.go          HTTP-Server, Flags, eingebettete Oberfläche
filter.go        jq (gojq) und GJSON ausführen, Zeitlimit, JSON-Lines-Erkennung, @uniq
convert.go       Ausgabeformate
ordered.go       JSON-Decoder mit Schlüsselreihenfolge, Zahlenbehandlung
jsonerr.go       versionsunabhängige Fehlerposition für ungültiges JSON
ai.go            KI-Endpunkte, Prompt-Aufbau, Antwort-Parsing, lokale Prüfung der Vorschläge
ai_providers.go  Anthropic, OpenAI, Gemini, OpenAI-kompatibel (nur net/http)
schema.go        Struktur bzw. Auszug der Eingabe als KI-Kontext
web/index.html   Oberfläche (Vanilla JS, Hell/Dunkel)
web/ai.js        KI-Leiste und Dialoge
docs/screenshots Bilder für diese README
```

Abhängigkeiten: [`github.com/itchyny/gojq`](https://github.com/itchyny/gojq) und [`github.com/tidwall/gjson`](https://github.com/tidwall/gjson); alles andere ist Go-Standardbibliothek.
