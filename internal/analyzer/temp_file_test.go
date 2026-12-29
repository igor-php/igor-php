package analyzer

import (
	"os"
	"strings"
	"testing"

	"github.com/igor-php/igor-php/pkg/symbol"
	sitter "github.com/tree-sitter/go-tree-sitter"
	php "github.com/tree-sitter/tree-sitter-php/bindings/go"
)

type safeNamespaceEngine struct {
	mockEngine
	safe map[string]bool
}

func (s *safeNamespaceEngine) IsSafeNamespace(className string) bool {
	return s.safe[className]
}

func runTempFileVisitor(t *testing.T, code string, engine Engine, framework string) []symbol.Finding {
	t.Helper()
	p := sitter.NewParser()
	defer p.Close()
	if err := p.SetLanguage(sitter.NewLanguage(php.LanguagePHP())); err != nil {
		t.Fatal(err)
	}
	content := []byte(code)
	tree := p.Parse(content, nil)
	defer tree.Close()

	if engine == nil {
		engine = &mockEngine{}
	}
	v := NewVisitor(content, engine)
	if framework != "" {
		v.SetFramework(framework)
	}
	v.Walk(tree.RootNode())

	var out []symbol.Finding
	for _, f := range v.Findings() {
		if f.Rule == symbol.RuleTempFileLeak {
			out = append(out, f)
		}
	}
	return out
}

func TestTempFileLeak_DetectionAndDeduplication(t *testing.T) {
	cases := []struct {
		name     string
		code     string
		wantMsgs []string
	}{
		{
			name: "sys_get_temp_dir with sprintf and file_put_contents returning new File",
			code: `<?php
namespace App\Service;
use Symfony\Component\HttpFoundation\File\File;
class CsvExporter {
    public function export(string $id, string $data): File {
        $path = sprintf('%s/%s.csv', sys_get_temp_dir(), $id);
        file_put_contents($path, $data);
        return new File($path);
    }
}`,
			wantMsgs: []string{"Temporary file written via 'file_put_contents' ($path) under sys_get_temp_dir()"},
		},
		{
			name: "tempnam followed by file_put_contents reports once on tempnam",
			code: `<?php
class PdfExporter {
    public function generate(string $html): string {
        $path = tempnam(sys_get_temp_dir(), 'x');
        file_put_contents($path, $html);
        return $path;
    }
}`,
			wantMsgs: []string{"Temporary file created with 'tempnam' ($path)"},
		},
		{
			name: "bare tempnam without variable",
			code: `<?php
class BareTempnam {
    public function ping(): void {
        tempnam(sys_get_temp_dir(), 'ping_');
    }
}`,
			wantMsgs: []string{"Temporary file created with 'tempnam' is not guaranteed"},
		},
		{
			name: "transitive dir variable with fopen wb copy and touch",
			code: `<?php
class MultiWriter {
    public function writeAll(string $src, string $id): void {
        $dir = sys_get_temp_dir();
        $a = $dir . '/a.bin' . $id;
        $h = fopen($a, 'wb');
        if ($h) { fclose($h); }

        $b = "$dir/$id.bin";
        copy($src, $b);

        $c = rtrim($dir, '/') . '/' . uniqid();
        touch($c);
    }
}`,
			wantMsgs: []string{
				"Temporary file written via 'fopen' ($a) under sys_get_temp_dir()",
				"Temporary file written via 'copy' ($b) under sys_get_temp_dir()",
				"Temporary file written via 'touch' ($c) under sys_get_temp_dir()",
			},
		},
		{
			name: "unlink outside finally or only in catch still leaks on exception",
			code: `<?php
class UnprotectedUnlink {
    public function withoutFinally(): void {
        $path = tempnam(sys_get_temp_dir(), 'leak_');
        $this->work($path);
        @unlink($path);
    }

    public function onlyInCatch(): void {
        $path = tempnam(sys_get_temp_dir(), 'catch_');
        try {
            $this->work($path);
        } catch (\Exception $e) {
            @unlink($path);
            throw $e;
        }
    }

    private function work(string $p): void {}
}`,
			wantMsgs: []string{
				"Temporary file created with 'tempnam' ($path)",
				"Temporary file created with 'tempnam' ($path)",
			},
		},
		{
			name: "BinaryFileResponse without deleteFileAfterSend or with false",
			code: `<?php
use Symfony\Component\HttpFoundation\BinaryFileResponse;
class DownloadController {
    public function missingDelete(string $data): BinaryFileResponse {
        $path = tempnam(sys_get_temp_dir(), 'dl_');
        file_put_contents($path, $data);
        return new BinaryFileResponse($path);
    }

    public function explicitFalse(string $data): BinaryFileResponse {
        $path = tempnam(sys_get_temp_dir(), 'dl_');
        file_put_contents($path, $data);
        return (new BinaryFileResponse($path))->deleteFileAfterSend(false);
    }

    public function controllerHelperWithoutDelete(string $data): BinaryFileResponse {
        $path = tempnam(sys_get_temp_dir(), 'dl_');
        file_put_contents($path, $data);
        return $this->file($path);
    }
}`,
			wantMsgs: []string{
				"Temporary file created with 'tempnam' ($path)",
				"Temporary file created with 'tempnam' ($path)",
				"Temporary file created with 'tempnam' ($path)",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			findings := runTempFileVisitor(t, tc.code, nil, "")
			if len(findings) != len(tc.wantMsgs) {
				t.Fatalf("got %d TempFileLeak findings (%+v), want %d", len(findings), findings, len(tc.wantMsgs))
			}
			for i, want := range tc.wantMsgs {
				if findings[i].Severity != "WARNING" {
					t.Errorf("finding %d severity = %q, want WARNING", i, findings[i].Severity)
				}
				if !strings.Contains(findings[i].Message, want) {
					t.Errorf("finding %d message = %q, want substring %q", i, findings[i].Message, want)
				}
			}
		})
	}
}

func TestTempFileLeak_ZeroFalsePositives(t *testing.T) {
	cases := []struct {
		name   string
		code   string
		engine Engine
	}{
		{
			name: "cleaned up in finally with guarded @unlink",
			code: `<?php
class SafeUnlink {
    public function run(string $data): string {
        $path = tempnam(sys_get_temp_dir(), 'ok_') ?: throw new \RuntimeException('fail');
        try {
            file_put_contents($path, $data);
            return sha1_file($path) ?: '';
        } finally {
            if ($path && file_exists($path)) {
                @unlink($path);
            }
        }
    }
}`,
		},
		{
			name: "cleaned up in finally with Symfony Filesystem remove and array remove",
			code: `<?php
class SafeFilesystem {
    public function __construct(private readonly object $fs) {}

    public function single(string $data): void {
        $path = sprintf('%s/%s', sys_get_temp_dir(), uniqid());
        try {
            file_put_contents($path, $data);
        } finally {
            $this->fs->remove($path);
        }
    }

    public function batch(string $data): void {
        $path = tempnam(sys_get_temp_dir(), 'batch_');
        try {
            file_put_contents($path, $data);
        } finally {
            $this->fs->remove([$path]);
        }
    }
}`,
		},
		{
			name: "cleaned up in finally with the File facade of Laravel",
			code: `<?php
use Illuminate\Support\Facades\File;
class SafeFacade {
    public function run(string $data): void {
        $path = tempnam(sys_get_temp_dir(), 'ok_');
        try {
            $this->render($path, $data);
        } finally {
            File::delete($path);
        }
    }
}`,
		},
		{
			name: "cleaned up via BinaryFileResponse deleteFileAfterSend variants",
			code: `<?php
use Symfony\Component\HttpFoundation\BinaryFileResponse;
use Symfony\Component\HttpFoundation\File\File;

class SafeDownloads {
    public function fluentTrue(string $data): BinaryFileResponse {
        $path = tempnam(sys_get_temp_dir(), 'dl_');
        file_put_contents($path, $data);
        return (new BinaryFileResponse($path))->deleteFileAfterSend(true);
    }

    public function fluentDefaultTrue(string $data): BinaryFileResponse {
        $path = tempnam(sys_get_temp_dir(), 'dl_');
        file_put_contents($path, $data);
        return (new BinaryFileResponse(new File($path)))->deleteFileAfterSend();
    }

    public function controllerFileHelper(string $data): BinaryFileResponse {
        $path = sprintf('%s/report.csv', sys_get_temp_dir());
        file_put_contents($path, $data);
        return $this->file($path, 'report.csv')->deleteFileAfterSend(true);
    }

    public function localResponseVariable(string $data): BinaryFileResponse {
        $path = tempnam(sys_get_temp_dir(), 'dl_');
        file_put_contents($path, $data);
        $response = new BinaryFileResponse($path);
        $response->deleteFileAfterSend(true);
        return $response;
    }

    public function laravelDownloadHelper(string $data) {
        $path = tempnam(sys_get_temp_dir(), 'dl_');
        file_put_contents($path, $data);
        return response()->download($path)->deleteFileAfterSend(true);
    }

    public function renamedWithExtension(string $data): BinaryFileResponse {
        $tmp = tempnam(sys_get_temp_dir(), 'xlsx_');
        $xlsx = $tmp . '.xlsx';
        rename($tmp, $xlsx);
        file_put_contents($xlsx, $data);
        return (new BinaryFileResponse($xlsx))->deleteFileAfterSend(true);
    }
}`,
		},
		{
			name: "purely reading from sys_get_temp_dir or copying from temp to permanent path",
			code: `<?php
class TempReader {
    public function inspect(string $file): ?string {
        $dir = sys_get_temp_dir();
        $path = $dir . '/' . basename($file);
        if (!file_exists($path) || !is_file($path)) {
            return null;
        }
        $fp = fopen($path, 'rb');
        if ($fp !== false) {
            fclose($fp);
        }
        $fpRead = fopen(sys_get_temp_dir() . '/other', 'r');
        if ($fpRead !== false) {
            fclose($fpRead);
        }
        copy($path, '/var/data/archive.txt');
        $contents = file_get_contents(sys_get_temp_dir() . '/foo');
        file_put_contents('/var/data/out.txt', $contents);
        return $contents ?: null;
    }
}`,
		},
		{
			name: "skips boot code constructor WorkerSafe igor-ignore SafeNamespaces and shadowed tempnam",
			code: `<?php
namespace App\SafeCheck;

use App\Attribute\WorkerSafe;
use function Vendor\Custom\tempnam;

$bootTmp = \tempnam(sys_get_temp_dir(), 'boot_');
(function () {
    $iifeTmp = \tempnam(sys_get_temp_dir(), 'iife_');
})();

class CheckedService {
    public function __construct() {
        $ctorTmp = \tempnam(sys_get_temp_dir(), 'ctor_');
    }

    #[WorkerSafe]
    public function safeMethod(): void {
        \tempnam(sys_get_temp_dir(), 'safe_');
    }

    public function ignoredLine(): void {
        // @igor-ignore
        $p = \tempnam(sys_get_temp_dir(), 'ignored_');
    }

    public function shadowedFunction(): void {
        $p = tempnam(sys_get_temp_dir(), 'custom_');
    }
}

#[WorkerSafe]
class WholeSafeClass {
    public function make(): void {
        \tempnam(sys_get_temp_dir(), 'cls_');
    }
}

class InSafeNamespace {
    public function make(): void {
        \tempnam(sys_get_temp_dir(), 'ns_');
    }
}`,
			engine: &safeNamespaceEngine{
				safe: map[string]bool{"App\\SafeCheck\\InSafeNamespace": true},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			findings := runTempFileVisitor(t, tc.code, tc.engine, "")
			if len(findings) != 0 {
				t.Fatalf("expected 0 TempFileLeak findings, got %d: %+v", len(findings), findings)
			}
		})
	}
}

func TestTempFileLeak_FixtureAndLaravelHint(t *testing.T) {
	content, err := os.ReadFile("../../test/fixtures/temp_file_leak.php")
	if err != nil {
		t.Fatal(err)
	}
	findings := runTempFileVisitor(t, string(content), nil, "")
	if len(findings) != 4 {
		t.Fatalf("expected 4 TempFileLeak findings in temp_file_leak.php fixture, got %d: %+v", len(findings), findings)
	}
	wantMethods := []string{"exportAsFile", "tempnamWithoutCleanup", "downloadWithoutDelete", "downloadWithDeleteFalse"}
	for i, want := range wantMethods {
		if findings[i].ContextMethod != want {
			t.Errorf("finding %d method = %q, want %q", i, findings[i].ContextMethod, want)
		}
	}

	laravelFindings := runTempFileVisitor(t, `<?php
class LaravelExport {
    public function run(): string {
        return tempnam(sys_get_temp_dir(), 'lv_');
    }
}`, nil, FrameworkLaravel)
	if len(laravelFindings) != 1 || !strings.Contains(laravelFindings[0].Remediation, "response()->download($path)") {
		t.Fatalf("expected Laravel-specific remediation hint, got %+v", laravelFindings)
	}
}

// Every way out of the method counts: a cleanup on one of them does not cover the others.
func TestTempFileLeak_EveryPath(t *testing.T) {
	content, err := os.ReadFile("../../test/fixtures/temp_file_paths.php")
	if err != nil {
		t.Fatal(err)
	}
	reported := map[string]bool{}
	for _, f := range runTempFileVisitor(t, string(content), nil, "") {
		reported[f.ContextMethod] = true
	}
	methods := 0
	for _, line := range strings.Split(string(content), "\n") {
		_, signature, ok := strings.Cut(line, " function ")
		if !ok {
			continue
		}
		name, _, _ := strings.Cut(signature, "(")
		switch {
		case strings.HasPrefix(name, "leaks"):
			if !reported[name] {
				t.Errorf("%s must be reported", name)
			}
		case strings.HasPrefix(name, "cleans"):
			if reported[name] {
				t.Errorf("%s must not be reported", name)
			}
		default:
			continue
		}
		methods++
	}
	if methods < 20 {
		t.Fatalf("only %d methods read in the fixture", methods)
	}
}
