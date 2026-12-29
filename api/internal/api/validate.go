package api

import (
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

// US tickers: letters and digits, with "." or "-" for share classes (BRK.B, BF-B).
var tickerRe = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,5}([.\-][A-Z0-9]{1,2})?$`)

const maxNameLen = 120

// normalizeTicker upper-cases and trims a ticker, and reports whether it is valid.
func normalizeTicker(s string) (string, bool) {
	t := strings.ToUpper(strings.TrimSpace(s))
	return t, tickerRe.MatchString(t)
}

// cleanName trims a company name and rejects control characters and over-long input.
func cleanName(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > maxNameLen {
		return "", false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return s, true
}

func validStatus(s string) bool { return s == "watching" || s == "holding" }

// tickerParam reads and validates the :ticker path parameter. On an invalid
// value it has already written the 400 response and returns false.
func tickerParam(c *gin.Context) (string, bool) {
	t, ok := normalizeTicker(c.Param("ticker"))
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid ticker"})
		return "", false
	}
	return t, true
}

// fail logs the real error and sends the client a generic message, so database
// and upstream-API details (which can include URLs) never leave the server.
func fail(c *gin.Context, status int, public string, err error) {
	slog.Error(public, "path", c.FullPath(), "status", status, "err", err)
	c.JSON(status, gin.H{"error": public})
}
