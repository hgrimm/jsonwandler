// JSON-Wandler – kleine Web-App, die JSON per jq- oder GJSON-Filter
// in andere Formate umwandelt. Ein einziges Binary, Oberfläche eingebettet.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

//go:embed web
var webFS embed.FS

// Request ist der Body von POST /api/convert.
type Request struct {
	Input   string  `json:"input"`
	Mode    string  `json:"mode"`   // "jq" (Standard) oder "gjson"
	Filter  string  `json:"filter"` // jq-Programm bzw. GJSON-Pfad
	Format  string  `json:"format"` // siehe formats in convert.go
	Slurp   bool    `json:"slurp"`  // jq: alle Eingabewerte zu einem Array (wie jq -s)
	Options Options `json:"options"`
}

// Response ist die Antwort von POST /api/convert.
type Response struct {
	Output  string  `json:"output"`
	Error   string  `json:"error,omitempty"`
	Warning string  `json:"warning,omitempty"`
	Count   int     `json:"count"`
	Ext     string  `json:"ext,omitempty"`
	Mime    string  `json:"mime,omitempty"`
	Millis  float64 `json:"ms"`
}

type server struct {
	maxBytes int64
	timeout  time.Duration

	aiEnabled   bool          // KI-Vorschläge verfügbar
	aiCustomURL bool          // eigene Basis-URL (OpenAI-kompatibel, z. B. Ollama) erlaubt
	aiEnvKeys   bool          // fehlende Tokens aus Umgebungsvariablen ergänzen
	aiTimeout   time.Duration // Zeitlimit je KI-Anfrage
	httpClient  *http.Client
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "Listen-Adresse (z. B. :8080 für alle Interfaces)")
	maxMB := flag.Int("max-mb", 50, "maximale Eingabegröße in MB")
	timeout := flag.Duration("timeout", 10*time.Second, "maximale Laufzeit eines Filters")
	aiOn := flag.Bool("ai", true, "KI-Filtervorschläge aktivieren")
	aiURL := flag.String("ai-custom-url", "auto", "eigene Basis-URLs für OpenAI-kompatible Endpunkte erlauben: on, off oder auto (nur bei Bindung an localhost)")
	aiEnv := flag.Bool("ai-env-keys", false, "fehlende API-Tokens aus ANTHROPIC_API_KEY, OPENAI_API_KEY, GEMINI_API_KEY bzw. JSONWANDLER_COMPAT_API_KEY nehmen")
	aiTimeout := flag.Duration("ai-timeout", 120*time.Second, "Zeitlimit je KI-Anfrage")
	flag.Parse()

	s := &server{
		maxBytes:    int64(*maxMB) << 20,
		timeout:     *timeout,
		aiEnabled:   *aiOn,
		aiEnvKeys:   *aiEnv,
		aiTimeout:   *aiTimeout,
		aiCustomURL: *aiURL == "on" || (*aiURL == "auto" && isLoopback(*addr)),
		httpClient:  &http.Client{Timeout: *aiTimeout + 5*time.Second},
	}
	static, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(static))
	mux.HandleFunc("POST /api/convert", s.handleConvert)
	mux.HandleFunc("GET /api/ai/info", s.handleAIInfo)
	mux.HandleFunc("POST /api/ai/models", s.handleAIModels)
	mux.HandleFunc("POST /api/ai/suggest", s.handleAISuggest)
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("ok\n"))
	})

	srv := &http.Server{
		Addr:              *addr,
		Handler:           securityHeaders(mux),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()

	log.Printf("JSON-Wandler läuft auf http://%s", displayAddr(*addr))
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func displayAddr(a string) string {
	if len(a) > 0 && a[0] == ':' {
		return "localhost" + a
	}
	return a
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		h.ServeHTTP(w, r)
	})
}

func (s *server) handleConvert(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("panic: %v", p)
			writeResp(w, http.StatusInternalServerError, Response{Error: fmt.Sprintf("interner Fehler: %v", p)})
		}
	}()

	r.Body = http.MaxBytesReader(w, r.Body, s.maxBytes)
	var req Request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeResp(w, http.StatusRequestEntityTooLarge,
				Response{Error: fmt.Sprintf("Eingabe zu groß (max. %d MB)", s.maxBytes>>20)})
			return
		}
		writeResp(w, http.StatusBadRequest, Response{Error: "ungültige Anfrage: " + err.Error()})
		return
	}
	if req.Format == "" {
		req.Format = "json"
	}
	f, ok := formats[req.Format]
	if !ok {
		writeResp(w, http.StatusBadRequest, Response{Error: fmt.Sprintf("unbekanntes Format %q", req.Format)})
		return
	}
	if req.Format == "csv" && req.Options.delim() == '\t' {
		f = Format{".tsv", "text/tab-separated-values"}
	}

	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), s.timeout)
	defer cancel()

	results, warn, err := runFilter(ctx, req)
	if err != nil {
		writeResp(w, http.StatusUnprocessableEntity, Response{Error: err.Error()})
		return
	}
	out, err := render(results, req.Format, req.Options)
	if err != nil {
		writeResp(w, http.StatusUnprocessableEntity, Response{Error: err.Error()})
		return
	}
	writeResp(w, http.StatusOK, Response{
		Output:  out,
		Warning: warn,
		Count:   len(results),
		Ext:     f.Ext,
		Mime:    f.Mime,
		Millis:  float64(time.Since(start).Microseconds()) / 1000,
	})
}

func writeResp(w http.ResponseWriter, status int, resp Response) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.Encode(resp)
}
