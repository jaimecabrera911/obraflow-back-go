package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net"
	"net/mail"
	"net/smtp"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

//go:embed templates/*.html
var templateFS embed.FS

// Message represents an outbound email using an embedded HTML template.
type Message struct {
	ToName   string
	ToEmail  string
	Subject  string
	Template string
	Data     any
}

// Mailer sends rendered HTML emails.
type Mailer interface {
	Send(ctx context.Context, msg Message) error
}

// Renderer renders an email template wrapped in layout.html.
type Renderer struct {
	layout    *template.Template
	templates map[string]*template.Template
}

// NewRenderer parses all embedded email templates.
func NewRenderer() (*Renderer, error) {
	layout, err := template.ParseFS(templateFS, "templates/layout.html")
	if err != nil {
		return nil, fmt.Errorf("parse mail layout: %w", err)
	}
	names := []string{"verify-email", "reset-password", "invitation"}
	templates := make(map[string]*template.Template, len(names))
	for _, name := range names {
		tpl, err := template.ParseFS(templateFS, "templates/"+name+".html")
		if err != nil {
			return nil, fmt.Errorf("parse mail template %s: %w", name, err)
		}
		templates[name] = tpl
	}
	return &Renderer{layout: layout, templates: templates}, nil
}

// Render executes the named template and wraps it inside layout.html.
func (r *Renderer) Render(templateName string, data any) (string, error) {
	tpl, ok := r.templates[templateName]
	if !ok {
		return "", fmt.Errorf("unknown mail template: %s", templateName)
	}
	var bodyBuf bytes.Buffer
	if err := tpl.Execute(&bodyBuf, data); err != nil {
		return "", fmt.Errorf("execute template %s: %w", templateName, err)
	}
	var fullBuf bytes.Buffer
	if err := r.layout.Execute(&fullBuf, struct {
		Body template.HTML
	}{
		Body: template.HTML(bodyBuf.String()),
	}); err != nil {
		return "", fmt.Errorf("execute layout: %w", err)
	}
	return fullBuf.String(), nil
}

// FileMailer writes rendered emails to disk under Directory (development/test transport).
type FileMailer struct {
	Directory string
	From      string
	Renderer  *Renderer
}

// Send writes a JSON + HTML mail record to Directory.
func (m *FileMailer) Send(_ context.Context, msg Message) error {
	htmlBody, err := m.Renderer.Render(msg.Template, msg.Data)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(m.Directory, 0o755); err != nil {
		return fmt.Errorf("create mail dir: %w", err)
	}
	record := struct {
		From    string    `json:"from"`
		To      string    `json:"to"`
		ToName  string    `json:"toName,omitempty"`
		Subject string    `json:"subject"`
		HTML    string    `json:"html"`
		SentAt  time.Time `json:"sentAt"`
	}{
		From:    m.From,
		To:      msg.ToEmail,
		ToName:  msg.ToName,
		Subject: msg.Subject,
		HTML:    htmlBody,
		SentAt:  time.Now().UTC(),
	}
	raw, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	safeTo := strings.NewReplacer("@", "_at_", "/", "_", `\`, "_", ":", "_").Replace(msg.ToEmail)
	filename := fmt.Sprintf("%d-%s-%s.json", time.Now().UTC().UnixNano(), msg.Template, safeTo)
	return os.WriteFile(filepath.Join(m.Directory, filename), raw, 0o600)
}

// SMTPMailer sends emails over SMTP using SMTP_URL.
type SMTPMailer struct {
	URL         string
	From        string
	TLSInsecure bool
	Renderer    *Renderer
}

// Send connects to SMTP_URL, upgrades via STARTTLS/TLS, and sends the email.
func (m *SMTPMailer) Send(_ context.Context, msg Message) error {
	htmlBody, err := m.Renderer.Render(msg.Template, msg.Data)
	if err != nil {
		return err
	}
	u, err := url.Parse(m.URL)
	if err != nil {
		return fmt.Errorf("invalid SMTP_URL: %w", err)
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		if u.Scheme == "smtps" {
			port = "465"
		} else {
			port = "587"
		}
	}
	addr := net.JoinHostPort(host, port)

	fromAddr, err := mail.ParseAddress(m.From)
	if err != nil {
		return fmt.Errorf("invalid MAIL_FROM: %w", err)
	}

	var auth smtp.Auth
	if u.User != nil {
		pass, _ := u.User.Password()
		auth = smtp.PlainAuth("", u.User.Username(), pass, host)
	}

	toHeader := msg.ToEmail
	if msg.ToName != "" {
		toHeader = (&mail.Address{Name: msg.ToName, Address: msg.ToEmail}).String()
	}

	payload := strings.Join([]string{
		"From: " + m.From,
		"To: " + toHeader,
		"Subject: " + msg.Subject,
		"MIME-Version: 1.0",
		"Content-Type: text/html; charset=\"UTF-8\"",
		"",
		htmlBody,
	}, "\r\n")

	tlsCfg := &tls.Config{
		ServerName:         host,
		InsecureSkipVerify: m.TLSInsecure,
	}

	if u.Scheme == "smtps" {
		conn, err := tls.Dial("tcp", addr, tlsCfg)
		if err != nil {
			return err
		}
		client, err := smtp.NewClient(conn, host)
		if err != nil {
			_ = conn.Close()
			return err
		}
		defer client.Close()
		if auth != nil {
			if err := client.Auth(auth); err != nil {
				return err
			}
		}
		return deliverSMTP(client, fromAddr.Address, msg.ToEmail, []byte(payload))
	}

	client, err := smtp.Dial(addr)
	if err != nil {
		return err
	}
	defer client.Close()
	if ok, _ := client.Extension("STARTTLS"); ok {
		if err := client.StartTLS(tlsCfg); err != nil {
			return err
		}
	}
	if auth != nil {
		if err := client.Auth(auth); err != nil {
			return err
		}
	}
	return deliverSMTP(client, fromAddr.Address, msg.ToEmail, []byte(payload))
}

func deliverSMTP(client *smtp.Client, from, to string, payload []byte) error {
	if err := client.Mail(from); err != nil {
		return err
	}
	if err := client.Rcpt(to); err != nil {
		return err
	}
	wc, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := wc.Write(payload); err != nil {
		_ = wc.Close()
		return err
	}
	if err := wc.Close(); err != nil {
		return err
	}
	return client.Quit()
}

// NewMailer constructs either FileMailer or SMTPMailer according to transport.
func NewMailer(transport, smtpURL, mailFrom string, tlsInsecure bool) (Mailer, error) {
	renderer, err := NewRenderer()
	if err != nil {
		return nil, err
	}
	if transport == "smtp" {
		return &SMTPMailer{
			URL:         smtpURL,
			From:        mailFrom,
			TLSInsecure: tlsInsecure,
			Renderer:    renderer,
		}, nil
	}
	return &FileMailer{
		Directory: filepath.Join("var", "mail"),
		From:      mailFrom,
		Renderer:  renderer,
	}, nil
}
