package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/igor-php/igor-php/internal/auditor"
	"github.com/igor-php/igor-php/internal/config"
)

// A dependency mutation igor could not check is a warning: a file holding nothing else is not
// reported as failed.
func TestExecuteAudit_UnreadDependencyCallIsAWarning(t *testing.T) {
	tmpDir := t.TempDir()
	file := filepath.Join(tmpDir, "src", "Service", "Greeter.php")
	_ = os.MkdirAll(filepath.Dir(file), 0755)
	code := `<?php
namespace App\Service;
class Greeter {
    public function __construct(private Mailbox $mailbox) {}
    public function greet(string $name): void { $this->mailbox->setRecipient($name); }
}
`
	_ = os.WriteFile(file, []byte(code), 0644)
	cfg := config.Config{TargetFile: file}
	aud := auditor.NewAuditor(cfg)
	auditList := collectFiles(tmpDir, cfg, aud)

	results := executeAudit(auditList, aud, cfg, config.Baseline{}, tmpDir)

	if len(results) != 1 || len(results[0].Findings) != 1 {
		t.Fatalf("expected one file with one finding, got %+v", results)
	}
	if got := results[0].Findings[0].Severity; got != "WARNING" {
		t.Errorf("Mailbox is declared in a file igor did not read: got severity %q, want WARNING", got)
	}
	if got := results[0].Status; got != "⚠️  WARN" {
		t.Errorf("a file holding only a warning: got status %q, want a warning status", got)
	}
}
