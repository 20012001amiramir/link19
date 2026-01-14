package redirect

import (
	_ "embed"
	"html/template"
	"net/http"
)

//go:embed interstitial.html
var interstitialHTML string

// InterstitialData holds data for template rendering
type InterstitialData struct {
	TargetURL         string
	DestinationDomain string
	IsHTTPS           bool
	CountdownSeconds  int
	PriceMonthly      int
	PriceYearly       int
	TelegramBotURL    string
}

// InterstitialRenderer handles rendering of interstitial page
type InterstitialRenderer struct {
	template *template.Template
}

// NewInterstitialRenderer creates new renderer
func NewInterstitialRenderer() (*InterstitialRenderer, error) {
	tmpl, err := template.New("interstitial").Parse(interstitialHTML)
	if err != nil {
		return nil, err
	}
	return &InterstitialRenderer{template: tmpl}, nil
}

// Render renders the interstitial page to the response writer
func (r *InterstitialRenderer) Render(w http.ResponseWriter, data InterstitialData) error {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.WriteHeader(http.StatusOK)

	return r.template.Execute(w, data)
}
