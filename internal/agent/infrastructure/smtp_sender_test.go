package infrastructure

import (
	"bufio"
	"context"
	"encoding/base64"
	"net"
	"strings"
	"testing"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
)

func TestBuildMessage(t *testing.T) {
	plain := agentdomain.Email{To: "me@example.com", Subject: "Report", Body: "hello"}
	msg := string(buildMessage("agent@example.com", plain))
	for _, want := range []string{"From: agent@example.com\r\n", "To: me@example.com\r\n", "Subject: Report\r\n", "Content-Type: text/plain; charset=utf-8\r\n", "\r\n\r\nhello"} {
		if !strings.Contains(msg, want) {
			t.Errorf("plain message lacks %q:\n%s", want, msg)
		}
	}

	withAttachment := agentdomain.Email{
		To: "me@example.com", Subject: "Ünïcode", Body: "<b>hi</b>", HTML: true,
		Attachments: []agentdomain.EmailAttachment{{Filename: "r.csv", ContentType: "text/csv", Content: []byte("a,b\n1,2\n")}},
	}
	msg = string(buildMessage("agent@example.com", withAttachment))
	for _, want := range []string{
		"Subject: =?utf-8?q?=C3=9Cn=C3=AFcode?=\r\n",
		"Content-Type: multipart/mixed; boundary=",
		"Content-Type: text/html; charset=utf-8",
		"Content-Type: text/csv",
		`Content-Disposition: attachment; filename=r.csv`,
		base64.StdEncoding.EncodeToString([]byte("a,b\n1,2\n")),
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("multipart message lacks %q:\n%s", want, msg)
		}
	}
}

// scriptedSMTPServer accepts one session with the minimal reply set and hands
// back the DATA payload it received.
func scriptedSMTPServer(t *testing.T) (addr string, data <-chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	out := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		r := bufio.NewReader(conn)
		w := bufio.NewWriter(conn)
		reply := func(s string) { _, _ = w.WriteString(s + "\r\n"); _ = w.Flush() }
		reply("220 test ESMTP")
		var payload strings.Builder
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			cmd := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(cmd, "EHLO"):
				reply("250-test")
				reply("250 AUTH PLAIN")
			case strings.HasPrefix(cmd, "AUTH PLAIN"):
				reply("235 ok")
			case strings.HasPrefix(cmd, "MAIL FROM"), strings.HasPrefix(cmd, "RCPT TO"):
				reply("250 ok")
			case cmd == "DATA":
				reply("354 go")
				for {
					l, err := r.ReadString('\n')
					if err != nil || l == ".\r\n" {
						break
					}
					payload.WriteString(l)
				}
				reply("250 queued")
			case cmd == "QUIT":
				reply("221 bye")
				out <- payload.String()
				return
			default:
				reply("250 ok")
			}
		}
	}()
	return ln.Addr().String(), out
}

func TestSMTPSender_SendEmail(t *testing.T) {
	addr, received := scriptedSMTPServer(t)
	host, port, _ := net.SplitHostPort(addr)
	var portNum int
	for _, c := range port {
		portNum = portNum*10 + int(c-'0')
	}
	sender := NewSMTPSender("agent@example.com", config.SMTPEmailConfig{
		Host: host, Port: portNum, TLS: config.SMTPTLSNone, Username: "user", Password: "pw",
	})
	err := sender.SendEmail(context.Background(), agentdomain.Email{To: "me@example.com", Subject: "Report", Body: "hello"})
	if err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	payload := <-received
	if !strings.Contains(payload, "Subject: Report") || !strings.Contains(payload, "hello") {
		t.Fatalf("server received:\n%s", payload)
	}
}

func TestSMTPSender_RejectsBadTLSMode(t *testing.T) {
	addr, _ := scriptedSMTPServer(t)
	host, _, _ := net.SplitHostPort(addr)
	sender := NewSMTPSender("agent@example.com", config.SMTPEmailConfig{Host: host, Port: 1, TLS: "ssl"})
	if err := sender.SendEmail(context.Background(), agentdomain.Email{To: "me@example.com"}); err == nil || !strings.Contains(err.Error(), "tls") {
		t.Fatalf("want tls mode error, got %v", err)
	}
}
