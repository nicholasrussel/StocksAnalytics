package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/tripleboys27/stock-dashboard/api/internal/news"
)

const maxRetries = 3

type GeminiClient struct {
	apiKey string
	model  string
	http   *http.Client
}

func NewGeminiClient(apiKey, model string) *GeminiClient {
	if model == "" {
		model = "gemini-3.1-flash-lite"
	}
	return &GeminiClient{
		apiKey: apiKey,
		model:  model,
		http:   &http.Client{Timeout: 30 * time.Second},
	}
}

type StockAnalysis struct {
	Sentiment  string   `json:"sentiment"`
	Summary    string   `json:"summary"`
	Highlights []string `json:"highlights"`
}

func (c *GeminiClient) AnalyzeStockNews(ctx context.Context, ticker string, items []news.Item) (*StockAnalysis, error) {
	if len(items) == 0 {
		return &StockAnalysis{
			Sentiment:  "netral",
			Summary:    "Tidak ada berita terbaru yang tersedia untuk dianalisis.",
			Highlights: []string{},
		}, nil
	}

	var sb strings.Builder
	limit := len(items)
	if limit > 15 {
		limit = 15
	}
	for _, item := range items[:limit] {
		sb.WriteString(fmt.Sprintf("- %s (%s)\n", item.Headline, item.Source))
		if item.Summary != "" {
			snippet := item.Summary
			if len(snippet) > 150 {
				snippet = snippet[:150]
			}
			sb.WriteString(fmt.Sprintf("  %s\n", snippet))
		}
	}

	prompt := fmt.Sprintf(`Kamu adalah analis keuangan yang membantu investor retail Indonesia.
Analisis berita saham %s berikut (7 hari terakhir). Berikan respons dalam JSON:
{"sentiment":"positif|netral|negatif","summary":"ringkasan 3-4 kalimat Bahasa Indonesia tentang kondisi saham dan hal yang perlu diperhatikan investor","highlights":["poin penting 1","poin penting 2","poin penting 3"]}

Berita:
%s`, ticker, sb.String())

	text, err := c.generate(ctx, prompt)
	if err != nil {
		return nil, err
	}

	var analysis StockAnalysis
	if err := json.Unmarshal([]byte(stripCodeFence(text)), &analysis); err != nil {
		return nil, fmt.Errorf("gemini: failed to parse JSON: %w — raw: %.200s", err, text)
	}
	if analysis.Highlights == nil {
		analysis.Highlights = []string{}
	}
	return &analysis, nil
}

// FundamentalsInsight is the LLM analysis of a company's financial scorecard.
type FundamentalsInsight struct {
	Summary     string   `json:"summary"`     // 3-4 kalimat gambaran umum
	Strengths   []string `json:"strengths"`   // kelebihan utama
	Risks       []string `json:"risks"`       // risiko utama
	Outlook     string   `json:"outlook"`     // "positif" | "netral" | "negatif"
	ContextNote string   `json:"context_note"` // kaitan dengan berita terkini
}

// AnalyzeFundamentals generates LLM insights from a scorecard + recent news headlines.
// metricsJSON is the JSON-encoded Scorecard; newsHeadlines is a list of recent news titles.
func (c *GeminiClient) AnalyzeFundamentals(ctx context.Context, ticker, metricsJSON string, newsHeadlines []string) (*FundamentalsInsight, error) {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Kamu adalah analis fundamental saham. Analisis kondisi keuangan %s berdasarkan data berikut.\n\n", ticker))
	sb.WriteString("=== DATA KEUANGAN ===\n")
	sb.WriteString(metricsJSON)
	sb.WriteString("\n\n")

	if len(newsHeadlines) > 0 {
		sb.WriteString("=== BERITA TERKINI ===\n")
		limit := 10
		if len(newsHeadlines) < limit {
			limit = len(newsHeadlines)
		}
		for _, h := range newsHeadlines[:limit] {
			sb.WriteString("- " + h + "\n")
		}
		sb.WriteString("\n")
	}

	sb.WriteString(`Berikan analisis dalam JSON berikut (jangan tambahkan teks lain):
{
  "summary": "gambaran kondisi keuangan 3-4 kalimat dalam Bahasa Indonesia, sebutkan angka kunci",
  "strengths": ["kelebihan 1", "kelebihan 2", "kelebihan 3"],
  "risks": ["risiko 1", "risiko 2"],
  "outlook": "positif|netral|negatif",
  "context_note": "1-2 kalimat kaitan antara kondisi keuangan dengan berita terkini di atas"
}`)

	text, err := c.generate(ctx, sb.String())
	if err != nil {
		return nil, err
	}

	var insight FundamentalsInsight
	if err := json.Unmarshal([]byte(stripCodeFence(text)), &insight); err != nil {
		return nil, fmt.Errorf("gemini: failed to parse fundamentals insight: %w — raw: %.200s", err, text)
	}
	if insight.Outlook == "" {
		insight.Outlook = "netral"
	}
	return &insight, nil
}

// SectorInsight is the LLM analysis of S&P 500 sector rotation.
type SectorInsight struct {
	Summary   string   `json:"summary"`   // 2-3 kalimat kondisi pasar
	Leaders   []string `json:"leaders"`   // penjelasan sektor pemimpin
	Laggards  []string `json:"laggards"`  // penjelasan sektor terlemah
	Watch     []string `json:"watch"`     // sektor yang perlu dicermati untuk riset ticker
	Sentiment string   `json:"sentiment"` // "positif" | "netral" | "negatif"
}

// AnalyzeSectors generates LLM insight about current sector rotation.
// sectorData is a plain-text list of "TICKER (Name): +/-X.XX%" sorted by performance.
func (c *GeminiClient) AnalyzeSectors(ctx context.Context, sectorData string) (*SectorInsight, error) {
	prompt := fmt.Sprintf(`Kamu adalah analis pasar saham Amerika untuk investor retail Indonesia.
Berikut performa sektor S&P 500 hari ini (sortir terbaik ke terburuk):

%s
Berikan analisis rotasi sektor dalam JSON (jangan tambahkan teks lain):
{
  "summary": "2-3 kalimat kondisi pasar hari ini dalam Bahasa Indonesia",
  "leaders": ["XLE memimpin karena ... (1 kalimat)", "XLI naik karena ..."],
  "laggards": ["XLU tertinggal karena ... (1 kalimat)"],
  "watch": ["sektor yang menarik untuk riset ticker baru, 1 kalimat per item"],
  "sentiment": "positif|netral|negatif"
}
leaders & laggards: 2-3 item masing-masing. watch: 1-2 item.`, sectorData)

	text, err := c.generate(ctx, prompt)
	if err != nil {
		return nil, err
	}

	var insight SectorInsight
	if err := json.Unmarshal([]byte(stripCodeFence(text)), &insight); err != nil {
		return nil, fmt.Errorf("gemini: failed to parse sector insight: %w — raw: %.200s", err, text)
	}
	if insight.Sentiment == "" {
		insight.Sentiment = "netral"
	}
	if insight.Leaders == nil {
		insight.Leaders = []string{}
	}
	if insight.Laggards == nil {
		insight.Laggards = []string{}
	}
	if insight.Watch == nil {
		insight.Watch = []string{}
	}
	return &insight, nil
}

type NewsAnalysis struct {
	Importance int    `json:"importance"`
	Sentiment  string `json:"sentiment"`
	Summary    string `json:"summary"`
}

// AnalyzeSingleNews scores one news article for importance (1-5), sentiment, and a short summary.
func (c *GeminiClient) AnalyzeSingleNews(ctx context.Context, ticker, title, snippet string) (*NewsAnalysis, error) {
	content := title
	if snippet != "" {
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		content += "\n" + snippet
	}

	prompt := fmt.Sprintf(`Kamu adalah analis keuangan. Nilai berita saham berikut untuk investor Indonesia.

Saham: %s
Berita: %s

Respons JSON (jangan tambahkan teks lain):
{"importance":3,"sentiment":"netral","summary":"ringkasan 1-2 kalimat Bahasa Indonesia"}

importance: 1=tidak relevan, 2=info umum, 3=perlu perhatian, 4=penting, 5=sangat kritis
sentiment: positif|netral|negatif`, ticker, content)

	text, err := c.generate(ctx, prompt)
	if err != nil {
		return nil, err
	}

	var analysis NewsAnalysis
	if err := json.Unmarshal([]byte(stripCodeFence(text)), &analysis); err != nil {
		return nil, fmt.Errorf("gemini: failed to parse news analysis: %w — raw: %.200s", err, text)
	}
	if analysis.Importance < 1 || analysis.Importance > 5 {
		analysis.Importance = 3
	}
	if analysis.Sentiment == "" {
		analysis.Sentiment = "netral"
	}
	return &analysis, nil
}

// AnalyzeMarketNews scores a batch of market-wide articles in a single request,
// which keeps the free-tier quota usage at one call per run. The result has the
// same length and order as items; an article the model skipped keeps a zero
// value (empty Summary), so callers can fall back to the source text.
func (c *GeminiClient) AnalyzeMarketNews(ctx context.Context, items []news.Item) ([]NewsAnalysis, error) {
	if len(items) == 0 {
		return nil, nil
	}

	var sb strings.Builder
	for i, item := range items {
		sb.WriteString(fmt.Sprintf("[%d] Judul: %s\n", i+1, item.Headline))
		if item.Source != "" {
			sb.WriteString(fmt.Sprintf("Sumber: %s\n", item.Source))
		}
		if snippet := item.Snippet(500); snippet != "" {
			sb.WriteString(fmt.Sprintf("Cuplikan: %s\n", snippet))
		}
		sb.WriteString("\n")
	}

	prompt := fmt.Sprintf(`Kamu adalah analis pasar untuk investor retail Indonesia.
Ringkas setiap berita ekonomi global dan kripto berikut agar bisa dipahami tanpa membuka tautannya.

%s
Respons JSON (jangan tambahkan teks lain), satu entri untuk setiap berita:
{"items":[{"id":1,"importance":3,"sentiment":"netral","summary":"ringkasan 1-2 kalimat Bahasa Indonesia"}]}

Aturan summary: gunakan hanya informasi dari judul dan cuplikan, jangan menambah angka atau fakta lain. Jika hanya ada judul, jelaskan isi judul itu apa adanya.
importance: 1=tidak relevan, 2=info umum, 3=perlu perhatian, 4=penting, 5=sangat kritis
sentiment: positif|netral|negatif (dampaknya terhadap pasar)`, sb.String())

	text, err := c.generateWithLimit(ctx, prompt, 2048)
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Items []struct {
			ID int `json:"id"`
			NewsAnalysis
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(stripCodeFence(text)), &parsed); err != nil {
		return nil, fmt.Errorf("gemini: failed to parse market news analysis: %w — raw: %.200s", err, text)
	}

	result := make([]NewsAnalysis, len(items))
	for _, p := range parsed.Items {
		if p.ID < 1 || p.ID > len(items) || strings.TrimSpace(p.Summary) == "" {
			continue
		}
		a := p.NewsAnalysis
		if a.Importance < 1 || a.Importance > 5 {
			a.Importance = 3
		}
		if a.Sentiment == "" {
			a.Sentiment = "netral"
		}
		result[p.ID-1] = a
	}
	return result, nil
}

// CandidateInput is what the model is told about one screener candidate. Every
// figure it may mention must appear in Facts or Risks.
type CandidateInput struct {
	Ticker   string
	Name     string
	Industry string
	Facts    []string
	Risks    []string
}

var (
	numberToken = regexp.MustCompile(`\d+(?:[.,]\d+)?`)
	// Names of SEC forms contain digits but are not figures.
	formNames = strings.NewReplacer("10-Q", "", "10-K", "", "8-K", "", "10-q", "", "10-k", "", "8-k", "")
)

// GroundedNumbers reports whether every number in text also appears in source.
// It is the guard against the model inventing figures.
func GroundedNumbers(text, source string) bool {
	for _, n := range numberToken.FindAllString(formNames.Replace(text), -1) {
		if !strings.Contains(source, n) {
			return false
		}
	}
	return true
}

// ExplainCandidates asks for a one-or-two sentence explanation per candidate,
// in a single request. A ticker is missing from the result when the model
// skipped it or its text mentioned a number that is not in the input; callers
// should then show the facts without an explanation.
func (c *GeminiClient) ExplainCandidates(ctx context.Context, in []CandidateInput) (map[string]string, error) {
	if len(in) == 0 {
		return map[string]string{}, nil
	}

	var sb strings.Builder
	source := map[string]string{}
	for _, cand := range in {
		sb.WriteString(fmt.Sprintf("[%s] %s", cand.Ticker, cand.Name))
		if cand.Industry != "" {
			sb.WriteString(" — industri: " + cand.Industry)
		}
		sb.WriteString("\n")
		var src strings.Builder
		for _, l := range cand.Facts {
			sb.WriteString("- " + l + "\n")
			src.WriteString(l + "\n")
		}
		for _, r := range cand.Risks {
			sb.WriteString("- Risiko: " + r + "\n")
			src.WriteString(r + "\n")
		}
		sb.WriteString("\n")
		source[cand.Ticker] = src.String()
	}

	prompt := fmt.Sprintf(`Kamu adalah analis saham untuk investor retail Indonesia. Berikut saham yang lolos penyaringan pertumbuhan dari laporan keuangan resmi.

%s
Untuk setiap saham tulis 1–2 kalimat Bahasa Indonesia (maksimal 220 karakter): mengapa angka-angka ini menarik diteliti, dan satu hal konkret yang perlu dicek di laporan 10-Q atau 10-K berikutnya.
Aturan: hanya boleh memakai angka yang tertulis di data, persis seperti penulisannya. Jangan menyarankan beli atau jual, jangan memprediksi harga, jangan menambah fakta tentang perusahaan di luar data.
Respons JSON (jangan tambahkan teks lain):
{"items":[{"ticker":"ABCD","summary":"..."}]}`, sb.String())

	text, err := c.generateWithLimit(ctx, prompt, 2048)
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Items []struct {
			Ticker  string `json:"ticker"`
			Summary string `json:"summary"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(stripCodeFence(text)), &parsed); err != nil {
		return nil, fmt.Errorf("gemini: failed to parse candidate explanations: %w — raw: %.200s", err, text)
	}

	out := map[string]string{}
	for _, item := range parsed.Items {
		src, known := source[item.Ticker]
		summary := strings.TrimSpace(item.Summary)
		if !known || summary == "" || len([]rune(summary)) > 320 {
			continue
		}
		if !GroundedNumbers(summary, src) {
			slog.Warn("gemini: explanation dropped, number not in input", "ticker", item.Ticker)
			continue
		}
		out[item.Ticker] = summary
	}
	return out, nil
}

// stripCodeFence removes markdown code fences (```json ... ```) from Gemini responses.
func stripCodeFence(s string) string {
	s = strings.TrimSpace(s)
	for _, fence := range []string{"```json", "```JSON", "```"} {
		if strings.HasPrefix(s, fence) {
			s = strings.TrimPrefix(s, fence)
			if idx := strings.LastIndex(s, "```"); idx != -1 {
				s = s[:idx]
			}
			return strings.TrimSpace(s)
		}
	}
	// Fallback: find the first '{' and last '}' to extract bare JSON object
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start != -1 && end != -1 && end > start {
		return s[start : end+1]
	}
	return s
}

func (c *GeminiClient) generate(ctx context.Context, prompt string) (string, error) {
	return c.generateWithLimit(ctx, prompt, 700)
}

func (c *GeminiClient) generateWithLimit(ctx context.Context, prompt string, maxOutputTokens int) (string, error) {
	apiURL := fmt.Sprintf(
		"https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent",
		c.model,
	)

	body := map[string]any{
		"contents": []map[string]any{
			{"parts": []map[string]any{{"text": prompt}}},
		},
		"generationConfig": map[string]any{
			"temperature":     0.3,
			"maxOutputTokens": maxOutputTokens,
		},
	}

	b, err := json.Marshal(body)
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, "POST", apiURL, bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", c.apiKey)

	var (
		resp    *http.Response
		lastErr error
	)
	for attempt := range maxRetries {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
			// rebuild request body (reader is consumed after first attempt)
			req, err = http.NewRequestWithContext(ctx, "POST", apiURL, bytes.NewReader(b))
			if err != nil {
				return "", err
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("x-goog-api-key", c.apiKey)
		}
		resp, err = c.http.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == 429 {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			lastErr = fmt.Errorf("gemini: status %d — %s", resp.StatusCode, string(body))
			slog.Warn("gemini retrying", "attempt", attempt+1, "status", resp.StatusCode)
			continue
		}
		break
	}
	if resp == nil {
		return "", lastErr
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		slog.Error("gemini error", "status", resp.StatusCode, "body", string(body))
		return "", fmt.Errorf("gemini: status %d — %s", resp.StatusCode, string(body))
	}

	var gr struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&gr); err != nil {
		return "", err
	}
	if len(gr.Candidates) == 0 || len(gr.Candidates[0].Content.Parts) == 0 {
		return "", fmt.Errorf("gemini: empty response")
	}
	return gr.Candidates[0].Content.Parts[0].Text, nil
}
