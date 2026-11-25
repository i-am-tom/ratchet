package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const body = `{"action":"opened"}`

func sign(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func deliver(h http.Handler, method, signature string) int {
	r := httptest.NewRequest(method, "/", strings.NewReader(body))
	if signature != "" {
		r.Header.Set("X-Hub-Signature-256", signature)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

func TestHandler(t *testing.T) {
	cases := map[string]struct {
		secret    string
		method    string
		signature string
		code      int
		events    int
	}{
		"valid":             {"s3cret", http.MethodPost, sign("s3cret", body), http.StatusAccepted, 1},
		"wrong secret":      {"s3cret", http.MethodPost, sign("other", body), http.StatusUnauthorized, 0},
		"missing signature": {"s3cret", http.MethodPost, "", http.StatusUnauthorized, 0},
		"not hex":           {"s3cret", http.MethodPost, "sha256=zz", http.StatusUnauthorized, 0},
		"sha1 signature":    {"s3cret", http.MethodPost, strings.Replace(sign("s3cret", body), "sha256=", "sha1=", 1), http.StatusUnauthorized, 0},
		"no secret":         {"", http.MethodPost, sign("", body), http.StatusUnauthorized, 0},
		"GET":               {"s3cret", http.MethodGet, sign("s3cret", body), http.StatusMethodNotAllowed, 0},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			events := make(chan struct{}, 1)
			if code := deliver(Handler(tc.secret, events), tc.method, tc.signature); code != tc.code {
				t.Errorf("code = %d, want %d", code, tc.code)
			}
			if len(events) != tc.events {
				t.Errorf("events = %d, want %d", len(events), tc.events)
			}
		})
	}
}

func TestHandlerDoesNotBlockOnPendingEvent(t *testing.T) {
	events := make(chan struct{}, 1)
	h := Handler("s3cret", events)
	for range 3 {
		if code := deliver(h, http.MethodPost, sign("s3cret", body)); code != http.StatusAccepted {
			t.Fatalf("code = %d, want %d", code, http.StatusAccepted)
		}
	}
	if len(events) != 1 {
		t.Errorf("events = %d, want 1", len(events))
	}
}
