package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const callerFinding = "Mutation detected on an injected dependency ($this->basket). Risk of State Leak in a worker."

// basketProject writes a service that keeps what it is given, and a caller of that service. It
// returns the project and the path of a baseline generated for it.
func basketProject(t *testing.T) (project, baselinePath string) {
	t.Helper()
	project = setupTestEnv(t)
	t.Cleanup(func() { _ = os.RemoveAll(project) })
	files := map[string]string{
		"Basket.php": `<?php
namespace App;
class Basket {
    private array $items = [];
    public function addItem(string $item): void { $this->items[] = $item; }
}
`,
		"Checkout.php": `<?php
namespace App;
class Checkout {
    public function __construct(private Basket $basket) {}
    public function run(): void { $this->basket->addItem('tea'); }
}
`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(project, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	baselinePath = filepath.Join(project, "igor-baseline.json")
	if out, err := exec.Command("go", "run", ".", "--generate-baseline", "--baseline", baselinePath, project).CombinedOutput(); err != nil {
		t.Fatalf("generating the baseline failed: %v\n%s", err, out)
	}
	return project, baselinePath
}

// A baseline entry on the write a dependency makes also covers the calls that reach it: the write
// is accepted once, for all its callers.
func TestBaseline_SourceEntryCoversItsCallers(t *testing.T) {
	project, baselinePath := basketProject(t)

	out, err := exec.Command("go", "run", ".", "--baseline", baselinePath, project).CombinedOutput()

	if err != nil {
		t.Errorf("the audit failed although the write is in the baseline: %v\n%s", err, out)
	}
	if strings.Contains(string(out), callerFinding) {
		t.Errorf("the caller is reported although the write is in the baseline:\n%s", out)
	}
}

// The baseline igor generates holds the write, not the call: an entry for the call, kept from a
// version that reported it, is stale.
func TestBaseline_SettledCallerEntryIsStale(t *testing.T) {
	project, baselinePath := basketProject(t)
	var baseline struct {
		Files map[string][]map[string]any `json:"files"`
	}
	data, err := os.ReadFile(baselinePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &baseline); err != nil {
		t.Fatal(err)
	}
	generated := len(baseline.Files["Checkout.php"])
	baseline.Files["Checkout.php"] = []map[string]any{{"rule_id": "DetectSingletonMutation", "message": callerFinding, "line": 5, "reason": "kept from an older version"}}
	data, err = json.Marshal(baseline)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(baselinePath, data, 0644); err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command("go", "run", ".", "--check-baseline", "--baseline", baselinePath, project).CombinedOutput()

	if generated != 0 {
		t.Errorf("the generated baseline holds %d entries for the caller, want none", generated)
	}
	if err == nil {
		t.Errorf("--check-baseline passed with an entry for a call igor no longer reports:\n%s", out)
	}
	if !strings.Contains(string(out), "Checkout.php:5: ") {
		t.Errorf("the stale entry of the caller is not listed:\n%s", out)
	}
}
