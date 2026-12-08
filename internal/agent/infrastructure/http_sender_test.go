package infrastructure

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
)

func TestHTTPEmailSender_SendEmail(t *testing.T) {
	var got httpEmailEnvelope
	var gotAuth, gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	sender := NewHTTPEmailSender("", config.HTTPEmailConfig{
		URL:     srv.URL + "/v0/inboxes/inbox/messages/send",
		Headers: map[string]string{"Authorization": "Bearer key"},
	})
	email := agentdomain.Email{
		To: "me@example.com", Subject: "Report", Body: "<p>hi</p>", HTML: true,
		Attachments: []agentdomain.EmailAttachment{{Filename: "r.txt", ContentType: "text/plain", Content: []byte("x")}},
	}
	if err := sender.SendEmail(context.Background(), email); err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	if gotMethod != http.MethodPost || gotAuth != "Bearer key" {
		t.Fatalf("method=%s auth=%q", gotMethod, gotAuth)
	}
	if got.To != "me@example.com" || got.Subject != "Report" || got.HTML != "<p>hi</p>" || got.Text != "" {
		t.Fatalf("envelope = %+v", got)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].Content != base64.StdEncoding.EncodeToString([]byte("x")) || got.Attachments[0].ContentType != "text/plain" {
		t.Fatalf("attachments = %+v", got.Attachments)
	}
}

func TestHTTPEmailSender_BearerToken(t *testing.T) {
	cases := []struct {
		name string
		cfg  config.HTTPEmailConfig
		want string
	}{
		{"token becomes the Authorization header", config.HTTPEmailConfig{BearerToken: "key"}, "Bearer key"},
		{"a configured header wins over the token", config.HTTPEmailConfig{BearerToken: "key", Headers: map[string]string{"Authorization": "Bearer other"}}, "Bearer other"},
		{"no token sends no header", config.HTTPEmailConfig{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotAuth string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotAuth = r.Header.Get("Authorization")
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()
			tc.cfg.URL = srv.URL
			if err := NewHTTPEmailSender("", tc.cfg).SendEmail(context.Background(), agentdomain.Email{To: "me@example.com"}); err != nil {
				t.Fatalf("SendEmail: %v", err)
			}
			if gotAuth != tc.want {
				t.Fatalf("Authorization = %q, want %q", gotAuth, tc.want)
			}
		})
	}
}

func TestHTTPEmailSender_NonSuccessStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"inbox not found"}`, http.StatusNotFound)
	}))
	defer srv.Close()

	sender := NewHTTPEmailSender("", config.HTTPEmailConfig{URL: srv.URL, Headers: map[string]string{"Authorization": "Bearer topsecret"}})
	err := sender.SendEmail(context.Background(), agentdomain.Email{To: "me@example.com"})
	if err == nil || !strings.Contains(err.Error(), "404") || !strings.Contains(err.Error(), "inbox not found") {
		t.Fatalf("want 404 error with body excerpt, got %v", err)
	}
	if strings.Contains(err.Error(), "topsecret") {
		t.Fatalf("error leaks the credential: %v", err)
	}
}
