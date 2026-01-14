package landing

import (
	_ "embed"
	"fmt"
	"html/template"
	"net/http"

	"redirectpro/pkg/logger"
)

//go:embed landing.html
var landingHTML string

// LandingData holds data for template rendering
type LandingData struct {
	TelegramBotURL string
	BaseURL        string
	LinksToday     int
	ResponseTime   string
}

// LandingHandler handles landing page requests
type LandingHandler struct {
	template    *template.Template
	telegramBot string
	baseURL     string
	logger      *logger.Logger
}

// NewLandingHandler creates new landing handler
func NewLandingHandler(telegramBot, baseURL string, log *logger.Logger) (*LandingHandler, error) {
	tmpl, err := template.New("landing").Parse(landingHTML)
	if err != nil {
		return nil, fmt.Errorf("failed to parse landing template: %w", err)
	}

	return &LandingHandler{
		template:    tmpl,
		telegramBot: telegramBot,
		baseURL:     baseURL,
		logger:      log,
	}, nil
}

// ServeLanding serves the landing page
func (h *LandingHandler) ServeLanding(w http.ResponseWriter, r *http.Request) {
	// Only serve landing for exact root path
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}

	data := LandingData{
		TelegramBotURL: fmt.Sprintf("https://t.me/%s", h.telegramBot),
		BaseURL:        h.baseURL,
		LinksToday:     12491, // TODO: fetch from Redis
		ResponseTime:   "~120мс",
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300") // 5 min cache

	if err := h.template.Execute(w, data); err != nil {
		h.logger.Error("Failed to render landing page: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
	}
}
