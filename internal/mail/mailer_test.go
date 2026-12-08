package mail

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileMailerAndRenderer(t *testing.T) {
	dir := t.TempDir()
	renderer, err := NewRenderer()
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	m := &FileMailer{
		Directory: dir,
		From:      "ObraFlow <no-reply@obraflow.local>",
		Renderer:  renderer,
	}

	err = m.Send(context.Background(), Message{
		ToName:   "Ana <script>",
		ToEmail:  "ana@acme.com",
		Subject:  "Verifica tu email en ObraFlow",
		Template: "verify-email",
		Data: struct {
			Name string
			URL  string
		}{Name: "Ana <script>", URL: "http://localhost:3000/verificar-email?token=abc"},
	})
	if err != nil {
		t.Fatalf("Send failed: %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 mail file, got %d (err=%v)", len(entries), err)
	}
	content, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	if err != nil {
		t.Fatalf("read mail file: %v", err)
	}
	text := string(content)
	if !strings.Contains(text, "Verificar mi email") || !strings.Contains(text, `\u003cscript\u003e`) && !strings.Contains(text, "&lt;script&gt;") {
		t.Fatalf("expected escaped HTML template in output: %s", text)
	}
}
