package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

//go:embed static templates
var content embed.FS

// Session represents an OpenClaw session
type Session struct {
	Key            string    `json:"key"`
	Kind           string    `json:"kind"`
	Channel        string    `json:"channel"`
	Label          string    `json:"label,omitempty"`
	DisplayName    string    `json:"displayName"`
	UpdatedAt      int64     `json:"updatedAt"`
	SessionID      string    `json:"sessionId"`
	Model          string    `json:"model,omitempty"`
	TotalTokens    int       `json:"totalTokens"`
	TranscriptPath string    `json:"transcriptPath,omitempty"`
	UpdatedTime    time.Time `json:"-"`
	IsActive       bool      `json:"-"`
	TypeBadge      string    `json:"-"`
	TypeColor      string    `json:"-"`
}

// TranscriptMessage represents a message in a transcript
type TranscriptMessage struct {
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	Model     string          `json:"model,omitempty"`
	Timestamp int64           `json:"timestamp,omitempty"`
	Time      time.Time       `json:"-"`
	Text      string          `json:"-"`
}

// Config holds app configuration
type Config struct {
	OpenClawDir string
	Port        string
	GatewayURL  string
}

var config Config
var templates *template.Template

func main() {
	// Load config from environment
	config = Config{
		OpenClawDir: getEnv("OPENCLAW_DIR", filepath.Join(os.Getenv("HOME"), ".openclaw")),
		Port:        getEnv("PORT", "3600"),
		GatewayURL:  getEnv("GATEWAY_URL", "http://localhost:4440"),
	}

	// Parse templates
	var err error
	templates, err = template.ParseFS(content, "templates/*.html")
	if err != nil {
		log.Fatal("Failed to parse templates:", err)
	}

	// Setup router
	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)

	// Static files
	staticFS, _ := fs.Sub(content, "static")
	r.Handle("/static/*", http.StripPrefix("/static/", http.FileServer(http.FS(staticFS))))

	// Routes
	r.Get("/", handleIndex)
	r.Get("/sessions", handleSessions)
	r.Get("/session/{id}", handleSessionDetail)
	r.Get("/api/sessions", handleAPIListSessions)
	r.Get("/api/session/{id}/transcript", handleAPITranscript)

	// Start server
	addr := ":" + config.Port
	log.Printf("🐾 OpenProwl starting on http://localhost%s", addr)
	log.Printf("   OpenClaw dir: %s", config.OpenClawDir)
	log.Fatal(http.ListenAndServe(addr, r))
}

func getEnv(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

func handleIndex(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/sessions", http.StatusFound)
}

func handleSessions(w http.ResponseWriter, r *http.Request) {
	sessions := loadSessions()
	
	data := map[string]interface{}{
		"Sessions": sessions,
		"Title":    "Sessions",
	}
	
	templates.ExecuteTemplate(w, "sessions.html", data)
}

func handleSessionDetail(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")
	
	transcript := loadTranscript(sessionID)
	session := findSession(sessionID)
	
	data := map[string]interface{}{
		"Session":    session,
		"Transcript": transcript,
		"Title":      "Session: " + sessionID[:8],
	}
	
	templates.ExecuteTemplate(w, "session.html", data)
}

func handleAPIListSessions(w http.ResponseWriter, r *http.Request) {
	sessions := loadSessions()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(sessions)
}

func handleAPITranscript(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")
	transcript := loadTranscript(sessionID)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(transcript)
}

func loadSessions() []Session {
	var sessions []Session
	
	// Read session files from OpenClaw directory
	sessionsDir := filepath.Join(config.OpenClawDir, "agents", "main", "sessions")
	
	files, err := os.ReadDir(sessionsDir)
	if err != nil {
		log.Printf("Failed to read sessions dir: %v", err)
		return sessions
	}
	
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".jsonl") {
			continue
		}
		
		sessionID := strings.TrimSuffix(f.Name(), ".jsonl")
		info, _ := f.Info()
		
		session := Session{
			SessionID:      sessionID,
			Key:            "agent:main:" + sessionID,
			TranscriptPath: f.Name(),
			UpdatedTime:    info.ModTime(),
			IsActive:       time.Since(info.ModTime()) < 30*time.Minute,
		}
		
		// Determine type from filename or content
		if strings.Contains(sessionID, "subagent") {
			session.TypeBadge = "SUB"
			session.TypeColor = "purple"
			session.Kind = "subagent"
		} else if strings.Contains(sessionID, "cron") {
			session.TypeBadge = "CRON"
			session.TypeColor = "orange"
			session.Kind = "cron"
		} else {
			session.TypeBadge = "MAIN"
			session.TypeColor = "cyan"
			session.Kind = "main"
		}
		
		// Get token count from last message
		transcript := loadTranscript(sessionID)
		if len(transcript) > 0 {
			session.TotalTokens = len(transcript)
		}
		
		sessions = append(sessions, session)
	}
	
	// Sort by updated time, most recent first
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].UpdatedTime.After(sessions[j].UpdatedTime)
	})
	
	return sessions
}

func loadTranscript(sessionID string) []TranscriptMessage {
	var messages []TranscriptMessage
	
	transcriptPath := filepath.Join(config.OpenClawDir, "agents", "main", "sessions", sessionID+".jsonl")
	
	data, err := os.ReadFile(transcriptPath)
	if err != nil {
		log.Printf("Failed to read transcript: %v", err)
		return messages
	}
	
	lines := strings.Split(string(data), "\n")
	for _, line := range lines {
		if line == "" {
			continue
		}
		
		var msg TranscriptMessage
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			continue
		}
		
		// Extract text content
		msg.Text = extractTextContent(msg.Content)
		if msg.Timestamp > 0 {
			msg.Time = time.UnixMilli(msg.Timestamp)
		}
		
		messages = append(messages, msg)
	}
	
	return messages
}

func extractTextContent(content json.RawMessage) string {
	// Try as string first
	var str string
	if json.Unmarshal(content, &str) == nil {
		return str
	}
	
	// Try as array of content blocks
	var blocks []map[string]interface{}
	if json.Unmarshal(content, &blocks) == nil {
		var texts []string
		for _, block := range blocks {
			if block["type"] == "text" {
				if text, ok := block["text"].(string); ok {
					texts = append(texts, text)
				}
			} else if block["type"] == "toolCall" {
				if name, ok := block["name"].(string); ok {
					texts = append(texts, fmt.Sprintf("[Tool: %s]", name))
				}
			}
		}
		return strings.Join(texts, "\n")
	}
	
	return string(content)
}

func findSession(sessionID string) *Session {
	sessions := loadSessions()
	for _, s := range sessions {
		if s.SessionID == sessionID {
			return &s
		}
	}
	return nil
}
