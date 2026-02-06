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

// SessionsJSON represents the sessions.json file structure
// Key is the session key like "agent:main:cron:..." or "agent:main:subagent:..."
type SessionsJSON map[string]SessionEntry

// SessionEntry is a single session from sessions.json
type SessionEntry struct {
	SessionID     string `json:"sessionId"`
	UpdatedAt     int64  `json:"updatedAt"`
	Label         string `json:"label,omitempty"`
	Channel       string `json:"channel"`
	Model         string `json:"model,omitempty"`
	TotalTokens   int    `json:"totalTokens"`
	ContextTokens int    `json:"contextTokens"`
	SpawnedBy     string `json:"spawnedBy,omitempty"`
}

// TranscriptEntry represents a line in the JSONL transcript
type TranscriptEntry struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	ParentID  string          `json:"parentId"`
	Timestamp string          `json:"timestamp"`
	Message   *MessageContent `json:"message,omitempty"`
	Version   int             `json:"version,omitempty"`
	CWD       string          `json:"cwd,omitempty"`
	Provider  string          `json:"provider,omitempty"`
	ModelID   string          `json:"modelId,omitempty"`
}

// MessageContent is the actual message payload
type MessageContent struct {
	Role         string          `json:"role"`
	Content      json.RawMessage `json:"content"`
	Model        string          `json:"model,omitempty"`
	Timestamp    int64           `json:"timestamp,omitempty"`
	Usage        *UsageInfo      `json:"usage,omitempty"`
	StopReason   string          `json:"stopReason,omitempty"`
	ErrorMessage string          `json:"errorMessage,omitempty"`
}

// UsageInfo contains token usage
type UsageInfo struct {
	Input       int       `json:"input"`
	Output      int       `json:"output"`
	CacheRead   int       `json:"cacheRead"`
	CacheWrite  int       `json:"cacheWrite"`
	TotalTokens int       `json:"totalTokens"`
	Cost        *CostInfo `json:"cost,omitempty"`
}

// CostInfo contains cost breakdown
type CostInfo struct {
	Total float64 `json:"total"`
}

// ContentBlock represents a content block in a message
type ContentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	Name      string          `json:"name,omitempty"`
	Thinking  string          `json:"thinking,omitempty"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// Session represents an OpenClaw session for display
type Session struct {
	SessionID    string
	Key          string
	Name         string // Label or derived name
	Model        string
	Provider     string
	Channel      string
	MessageCount int
	TotalTokens  int
	TotalCost    float64
	UpdatedTime  time.Time
	IsActive     bool
	TypeBadge    string
	TypeColor    string
	Kind         string
	CWD          string
}

// DisplayMessage is a parsed message for display
type DisplayMessage struct {
	Role        string
	Content     string
	Time        time.Time
	Model       string
	Tokens      int
	Cost        float64
	IsError     bool
	ErrorMsg    string
	ToolCalls   []string
	HasThinking bool
}

// Config holds app configuration
type Config struct {
	OpenClawDir string
	Port        string
}

var config Config
var templates *template.Template

func main() {
	// Load config from environment
	config = Config{
		OpenClawDir: getEnv("OPENCLAW_DIR", filepath.Join(os.Getenv("HOME"), ".openclaw")),
		Port:        getEnv("PORT", "3600"),
	}

	// Parse templates with custom functions
	funcMap := template.FuncMap{
		"truncate": func(s string, n int) string {
			if len(s) <= n {
				return s
			}
			return s[:n] + "..."
		},
		"formatCost": func(c float64) string {
			return fmt.Sprintf("$%.4f", c)
		},
	}

	var err error
	templates, err = template.New("").Funcs(funcMap).ParseFS(content, "templates/*.html")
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
	r.Get("/partials/sessions", handleSessionsPartial)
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

	// Split into categories
	var activeSessions []Session
	var idleSessions []Session
	var subAgents []Session
	var cronJobs []Session
	var totalTokens int
	var totalCost float64

	for _, s := range sessions {
		totalTokens += s.TotalTokens
		totalCost += s.TotalCost

		// Categorize by type
		switch s.Kind {
		case "subagent":
			subAgents = append(subAgents, s)
		case "cron":
			cronJobs = append(cronJobs, s)
		default:
			// Main sessions split by active/idle
			if s.IsActive {
				activeSessions = append(activeSessions, s)
			} else {
				idleSessions = append(idleSessions, s)
			}
		}
	}

	data := map[string]interface{}{
		"Sessions":       sessions,
		"ActiveSessions": activeSessions,
		"IdleSessions":   idleSessions,
		"SubAgents":      subAgents,
		"CronJobs":       cronJobs,
		"Title":          "Dashboard",
		"TotalCount":     len(sessions),
		"ActiveCount":    len(activeSessions),
		"SubCount":       len(subAgents),
		"CronCount":      len(cronJobs),
		"TotalTokens":    totalTokens,
		"TotalCost":      totalCost,
		"Page":           "sessions",
	}

	if err := templates.ExecuteTemplate(w, "base", data); err != nil {
		log.Printf("Template error: %v", err)
		http.Error(w, err.Error(), 500)
	}
}

func handleSessionsPartial(w http.ResponseWriter, r *http.Request) {
	sessions := loadSessions()

	// Split into categories
	var activeSessions []Session
	var idleSessions []Session
	var subAgents []Session
	var cronJobs []Session
	var totalTokens int
	var totalCost float64

	for _, s := range sessions {
		totalTokens += s.TotalTokens
		totalCost += s.TotalCost

		switch s.Kind {
		case "subagent":
			subAgents = append(subAgents, s)
		case "cron":
			cronJobs = append(cronJobs, s)
		default:
			if s.IsActive {
				activeSessions = append(activeSessions, s)
			} else {
				idleSessions = append(idleSessions, s)
			}
		}
	}

	data := map[string]interface{}{
		"Sessions":       sessions,
		"ActiveSessions": activeSessions,
		"IdleSessions":   idleSessions,
		"SubAgents":      subAgents,
		"CronJobs":       cronJobs,
		"TotalCount":     len(sessions),
		"ActiveCount":    len(activeSessions),
		"SubCount":       len(subAgents),
		"CronCount":      len(cronJobs),
		"TotalTokens":    totalTokens,
		"TotalCost":      totalCost,
	}

	if err := templates.ExecuteTemplate(w, "dashboard_content", data); err != nil {
		log.Printf("Template error: %v", err)
		http.Error(w, err.Error(), 500)
	}
}

func handleSessionDetail(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")

	session, messages := loadSessionDetail(sessionID)

	data := map[string]interface{}{
		"Session":  session,
		"Messages": messages,
		"Title":    "Session: " + sessionID[:8],
		"Page":     "session",
	}

	if err := templates.ExecuteTemplate(w, "base", data); err != nil {
		log.Printf("Template error: %v", err)
		http.Error(w, err.Error(), 500)
	}
}

func handleAPIListSessions(w http.ResponseWriter, r *http.Request) {
	sessions := loadSessions()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(sessions)
}

func handleAPITranscript(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")
	_, messages := loadSessionDetail(sessionID)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(messages)
}

// loadSessionsFromJSON reads the sessions.json metadata file
func loadSessionsFromJSON() SessionsJSON {
	sessionsFile := filepath.Join(config.OpenClawDir, "agents", "main", "sessions", "sessions.json")

	data, err := os.ReadFile(sessionsFile)
	if err != nil {
		log.Printf("Failed to read sessions.json: %v", err)
		return nil
	}

	var sessions SessionsJSON
	if err := json.Unmarshal(data, &sessions); err != nil {
		log.Printf("Failed to parse sessions.json: %v", err)
		return nil
	}

	return sessions
}

// parseSessionKind extracts kind from session key like "agent:main:cron:..." or "agent:main:subagent:..."
func parseSessionKind(key string) string {
	parts := strings.Split(key, ":")
	if len(parts) >= 3 {
		switch parts[2] {
		case "cron":
			return "cron"
		case "subagent":
			return "subagent"
		case "main":
			return "main"
		}
	}
	return "main"
}

func loadSessions() []Session {
	var sessions []Session
	seen := make(map[string]bool)

	// Load session metadata from sessions.json for labels/metadata
	sessionsData := loadSessionsFromJSON()

	// Build a map of sessionID -> metadata for quick lookup
	sessionMeta := make(map[string]struct {
		Key   string
		Entry SessionEntry
	})
	if sessionsData != nil {
		for key, entry := range sessionsData {
			sessionMeta[entry.SessionID] = struct {
				Key   string
				Entry SessionEntry
			}{key, entry}
		}
	}

	// Scan all transcript files to get ALL sessions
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
		if seen[sessionID] {
			continue
		}
		seen[sessionID] = true

		info, _ := f.Info()

		session := Session{
			SessionID:   sessionID,
			UpdatedTime: info.ModTime(),
			IsActive:    time.Since(info.ModTime()) < 30*time.Minute,
		}

		// Check if we have metadata from sessions.json
		if meta, ok := sessionMeta[sessionID]; ok {
			session.Key = meta.Key
			session.Name = meta.Entry.Label
			session.Model = meta.Entry.Model
			session.Channel = meta.Entry.Channel
			session.TotalTokens = meta.Entry.TotalTokens
			session.Kind = parseSessionKind(meta.Key)
			// Use the metadata timestamp if available (more accurate)
			if meta.Entry.UpdatedAt > 0 {
				session.UpdatedTime = time.UnixMilli(meta.Entry.UpdatedAt)
				session.IsActive = time.Since(session.UpdatedTime) < 30*time.Minute
			}
		} else {
			// No metadata - detect kind from content
			session.Kind = detectSessionKind(sessionID)
		}

		// Derive display name if no label
		if session.Name == "" {
			switch session.Kind {
			case "main":
				session.Name = "main"
			case "cron":
				if session.Key != "" {
					parts := strings.Split(session.Key, ":")
					if len(parts) >= 4 {
						cronID := parts[3]
						if len(cronID) > 8 {
							cronID = cronID[:8]
						}
						session.Name = "cron-" + cronID
					} else {
						session.Name = "cron"
					}
				} else {
					session.Name = "cron-" + sessionID[:8]
				}
			case "subagent":
				session.Name = sessionID[:12]
			default:
				session.Name = sessionID[:12]
			}
		}

		// Set badge and color
		switch session.Kind {
		case "subagent":
			session.TypeBadge = "SUB"
			session.TypeColor = "purple"
		case "cron":
			session.TypeBadge = "CRON"
			session.TypeColor = "orange"
		default:
			session.TypeBadge = "MAIN"
			session.TypeColor = "cyan"
		}

		// Parse transcript for cost/message data
		parseSessionCost(sessionID, &session)

		sessions = append(sessions, session)
	}

	// Sort by updated time, most recent first
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].UpdatedTime.After(sessions[j].UpdatedTime)
	})

	return sessions
}

// loadSessionsFromFiles is the fallback when sessions.json is unavailable
func loadSessionsFromFiles() []Session {
	var sessions []Session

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
			SessionID:   sessionID,
			Name:        sessionID[:12],
			UpdatedTime: info.ModTime(),
			IsActive:    time.Since(info.ModTime()) < 30*time.Minute,
		}

		// Parse transcript for metadata
		parseSessionMetadata(sessionID, &session)

		// Determine type by analyzing first message content
		session.Kind = detectSessionKind(sessionID)
		switch session.Kind {
		case "subagent":
			session.TypeBadge = "SUB"
			session.TypeColor = "purple"
		case "cron":
			session.TypeBadge = "CRON"
			session.TypeColor = "orange"
		default:
			session.TypeBadge = "MAIN"
			session.TypeColor = "cyan"
			session.Kind = "main"
		}

		sessions = append(sessions, session)
	}

	// Sort by updated time, most recent first
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].UpdatedTime.After(sessions[j].UpdatedTime)
	})

	return sessions
}

func parseSessionCost(sessionID string, session *Session) {
	transcriptPath := filepath.Join(config.OpenClawDir, "agents", "main", "sessions", sessionID+".jsonl")

	data, err := os.ReadFile(transcriptPath)
	if err != nil {
		return
	}

	lines := strings.Split(string(data), "\n")
	for _, line := range lines {
		if line == "" {
			continue
		}

		var entry TranscriptEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}

		// Get session CWD
		if entry.Type == "session" && entry.CWD != "" {
			session.CWD = entry.CWD
		}

		// Count messages and cost
		if entry.Type == "message" && entry.Message != nil {
			session.MessageCount++
			if entry.Message.Usage != nil && entry.Message.Usage.Cost != nil {
				session.TotalCost += entry.Message.Usage.Cost.Total
			}
		}
	}
}

func parseSessionMetadata(sessionID string, session *Session) {
	transcriptPath := filepath.Join(config.OpenClawDir, "agents", "main", "sessions", sessionID+".jsonl")

	data, err := os.ReadFile(transcriptPath)
	if err != nil {
		return
	}

	lines := strings.Split(string(data), "\n")
	for _, line := range lines {
		if line == "" {
			continue
		}

		var entry TranscriptEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}

		// Get session CWD
		if entry.Type == "session" && entry.CWD != "" {
			session.CWD = entry.CWD
		}

		// Get model info
		if entry.Type == "model_change" && entry.ModelID != "" {
			session.Model = entry.ModelID
			session.Provider = entry.Provider
		}

		// Count messages and tokens
		if entry.Type == "message" && entry.Message != nil {
			session.MessageCount++
			if entry.Message.Usage != nil {
				session.TotalTokens += entry.Message.Usage.TotalTokens
				if entry.Message.Usage.Cost != nil {
					session.TotalCost += entry.Message.Usage.Cost.Total
				}
			}
		}
	}
}

func loadSessionDetail(sessionID string) (*Session, []DisplayMessage) {
	session := &Session{SessionID: sessionID}
	var messages []DisplayMessage

	// Try to get name from sessions.json
	sessionsData := loadSessionsFromJSON()
	for key, entry := range sessionsData {
		if entry.SessionID == sessionID {
			session.Key = key
			session.Name = entry.Label
			session.Kind = parseSessionKind(key)
			session.Model = entry.Model
			session.TotalTokens = entry.TotalTokens
			break
		}
	}

	transcriptPath := filepath.Join(config.OpenClawDir, "agents", "main", "sessions", sessionID+".jsonl")

	data, err := os.ReadFile(transcriptPath)
	if err != nil {
		log.Printf("Failed to read transcript: %v", err)
		return session, messages
	}

	lines := strings.Split(string(data), "\n")
	for _, line := range lines {
		if line == "" {
			continue
		}

		var entry TranscriptEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}

		// Update session metadata
		if entry.Type == "session" && entry.CWD != "" {
			session.CWD = entry.CWD
		}
		if entry.Type == "model_change" && entry.ModelID != "" {
			if session.Model == "" {
				session.Model = entry.ModelID
			}
			session.Provider = entry.Provider
		}

		// Parse messages
		if entry.Type == "message" && entry.Message != nil {
			msg := DisplayMessage{
				Role:  entry.Message.Role,
				Model: entry.Message.Model,
			}

			// Parse timestamp
			if entry.Message.Timestamp > 0 {
				msg.Time = time.UnixMilli(entry.Message.Timestamp)
			} else if entry.Timestamp != "" {
				msg.Time, _ = time.Parse(time.RFC3339, entry.Timestamp)
			}

			// Parse usage
			if entry.Message.Usage != nil {
				msg.Tokens = entry.Message.Usage.TotalTokens
				if entry.Message.Usage.Cost != nil {
					msg.Cost = entry.Message.Usage.Cost.Total
				}
				session.TotalCost += msg.Cost
			}

			// Check for errors
			if entry.Message.StopReason == "error" {
				msg.IsError = true
				msg.ErrorMsg = entry.Message.ErrorMessage
			}

			// Parse content
			msg.Content, msg.ToolCalls, msg.HasThinking = parseContent(entry.Message.Content)

			session.MessageCount++
			messages = append(messages, msg)
		}
	}

	// Set type badge/color if not already set
	if session.Kind == "" {
		session.Kind = detectSessionKind(sessionID)
	}
	switch session.Kind {
	case "subagent":
		session.TypeBadge = "SUB"
		session.TypeColor = "purple"
	case "cron":
		session.TypeBadge = "CRON"
		session.TypeColor = "orange"
	default:
		session.TypeBadge = "MAIN"
		session.TypeColor = "cyan"
	}

	return session, messages
}

// detectSessionKind looks at the first few messages to determine if this is a cron or subagent session
func detectSessionKind(sessionID string) string {
	transcriptPath := filepath.Join(config.OpenClawDir, "agents", "main", "sessions", sessionID+".jsonl")

	data, err := os.ReadFile(transcriptPath)
	if err != nil {
		return "main"
	}

	lines := strings.Split(string(data), "\n")

	// Check first 20 lines for indicators
	for i, line := range lines {
		if i > 20 || line == "" {
			break
		}

		// Cron indicators
		if strings.Contains(line, "HEARTBEAT") ||
			strings.Contains(line, "heartbeat") ||
			strings.Contains(line, "Cron:") ||
			strings.Contains(line, "autonomous dev check-in") ||
			strings.Contains(line, "scheduled task") {
			return "cron"
		}

		// Subagent indicators
		if strings.Contains(line, "background task") ||
			strings.Contains(line, "sub-agent") ||
			strings.Contains(line, "subagent") ||
			strings.Contains(line, `"task":`) ||
			strings.Contains(line, "sessions_spawn") {
			return "subagent"
		}
	}

	return "main"
}

func parseContent(raw json.RawMessage) (text string, toolCalls []string, hasThinking bool) {
	if len(raw) == 0 {
		return "", nil, false
	}

	// Try as string first
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return str, nil, false
	}

	// Try as array of content blocks
	var blocks []ContentBlock
	if json.Unmarshal(raw, &blocks) == nil {
		var texts []string
		for _, block := range blocks {
			switch block.Type {
			case "text":
				texts = append(texts, block.Text)
			case "toolCall":
				toolCalls = append(toolCalls, block.Name)
			case "thinking":
				hasThinking = true
			}
		}
		return strings.Join(texts, "\n"), toolCalls, hasThinking
	}

	return string(raw), nil, false
}
