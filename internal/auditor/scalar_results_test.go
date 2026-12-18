package auditor

import (
	"testing"

	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

// A value a dependency returns as a scalar (a serial number, a count) is not an object the method
// could change: handing it to a setter of a local object changes nothing of the dependency. An
// object the dependency returns, or a value of an unknown or mixed type, keeps the finding.
func TestResolveDependencyMutations_ScalarResults(t *testing.T) {
	paths := writeFiles(t, t.TempDir(), map[string]string{
		"SerialSource.php": `<?php
namespace App\Post;
class SerialSource {
    private Letter $template;
    public function nextSerial(): string { return 'A-1'; }
    public function nextCount(): ?int { return 1; }
    public function nextCode(): int|string { return 1; }
    public function nextLetter(): Letter { return $this->template; }
    public function nextAnything() { return $this->template; }
    public function nextEither(): string|Letter { return $this->template; }
    public function nextBatch(): array { return [$this->template]; }
}`,
		"Letter.php": `<?php
namespace App\Post;
class Letter {
    public function withMark(mixed $mark): static { return clone $this; }
}`,
		"LetterDesk.php": `<?php
namespace App\Post;
class LetterDesk {
    public function __construct(private SerialSource $source) {}
    public function setMarked(): Letter {
        $letter = new Letter();
        $letter = $letter->withMark($this->source->nextSerial());
        return $letter;
    }
    public function setCounted(): Letter {
        $letter = new Letter();
        return $letter->withMark($this->source->nextCount());
    }
    public function setCoded(): Letter {
        $letter = new Letter();
        return $letter->withMark($this->source->nextCode());
    }
    public function setSerialMark(): Letter {
        $serial = $this->source->nextSerial();
        $letter = new Letter();
        return $letter->withMark($serial);
    }
    public function setCopied(): Letter {
        $letter = new Letter();
        return $letter->withMark($this->source->nextLetter());
    }
    public function setUntyped(): Letter {
        $letter = new Letter();
        return $letter->withMark($this->source->nextAnything());
    }
    public function setEither(): Letter {
        $letter = new Letter();
        return $letter->withMark($this->source->nextEither());
    }
    public function setBatch(): Letter {
        $letter = new Letter();
        return $letter->withMark($this->source->nextBatch());
    }
}`,
		"LetterController.php": `<?php
namespace App\Controller;
use App\Post\LetterDesk;
class LetterController {
    public function __construct(private LetterDesk $desk) {}
    public function mark(): void { $this->desk->setMarked(); }
    public function count(): void { $this->desk->setCounted(); }
    public function code(): void { $this->desk->setCoded(); }
    public function serial(): void { $this->desk->setSerialMark(); }
    public function copy(): void { $this->desk->setCopied(); }
    public function untyped(): void { $this->desk->setUntyped(); }
    public function either(): void { $this->desk->setEither(); }
    public function batch(): void { $this->desk->setBatch(); }
}`,
	})
	aud := NewAuditor(config.Config{})
	shared := map[string]symbol.SymfonyService{}
	for _, class := range []string{`App\Post\SerialSource`, `App\Post\LetterDesk`, `App\Controller\LetterController`} {
		shared[class] = symbol.SymfonyService{Class: class, Shared: true}
	}
	aud.Symfony = &SymfonyBridge{Container: &symbol.SymfonyContainer{Definitions: shared}, ClassToFile: map[string]string{
		`App\Post\SerialSource`:           paths["SerialSource.php"],
		`App\Post\Letter`:                 paths["Letter.php"],
		`App\Post\LetterDesk`:             paths["LetterDesk.php"],
		`App\Controller\LetterController`: paths["LetterController.php"],
	}}
	var results []symbol.AuditStatus
	for _, name := range []string{"LetterController.php", "LetterDesk.php", "SerialSource.php", "Letter.php"} {
		findings, err := aud.Audit(paths[name], nil)
		if err != nil {
			t.Fatal(err)
		}
		results = append(results, symbol.AuditStatus{FilePath: paths[name], Findings: findings})
	}
	cases := []dependencyCallCase{
		{"mark", callDropped, "", "setMarked() marks a new letter with a string its source returns"},
		{"count", callDropped, "", "setCounted() marks a new letter with a nullable int"},
		{"code", callDropped, "", "setCoded() marks a new letter with an int or a string"},
		{"serial", callDropped, "", "setSerialMark() marks a new letter with a string held in a local"},

		{"copy", callError, "", "setCopied() hands a letter its source holds to a method that may change it"},
		{"untyped", callError, "", "nextAnything() declares no return type"},
		{"either", callError, "", "nextEither() may return a letter"},
		{"batch", callError, "", "nextBatch() returns an array, which may hold the source's letters"},
	}
	before := injectedMutations(results[0].Findings)
	for _, c := range cases {
		if !before[c.method] {
			t.Errorf("%s: expected the name-based finding before the method is read", c.method)
		}
	}

	aud.ResolveDependencyMutations(results)

	var findings []symbol.Finding
	for _, r := range results {
		findings = append(findings, r.Findings...)
	}
	assertDependencyCalls(t, findings, "LetterController", cases)
}
