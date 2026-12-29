package main

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/igor-php/igor-php/internal/auditor"
	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

func tagged(names ...string) []any {
	tags := make([]any, 0, len(names))
	for _, n := range names {
		tags = append(tags, map[string]any{"name": n})
	}
	return tags
}

func TestOutOfRequestCategory(t *testing.T) {
	tests := []struct {
		name string
		id   string
		def  symbol.SymfonyService
		want string
	}{
		{"console command", "console.command.cache_clear", symbol.SymfonyService{Class: `X\CacheClearCommand`, Tags: tagged("console.command")}, "console"},
		{"data collector", "data_collector.request", symbol.SymfonyService{Class: `X\RequestDataCollector`, Tags: tagged("data_collector", "kernel.reset")}, "profiler"},
		{"cache warmer", "x.warmer", symbol.SymfonyService{Class: `X\Warmer`, Tags: tagged("kernel.cache_warmer")}, "cache warmer"},
		{"cache clearer", "x.clearer", symbol.SymfonyService{Class: `X\Clearer`, Tags: tagged("kernel.cache_clearer")}, "cache clearer"},
		{"routing loader", "routing.loader.yml", symbol.SymfonyService{Class: `X\YamlFileLoader`, Tags: tagged("routing.loader")}, "routing loader"},
		{"translation loader", "translation.loader.xliff", symbol.SymfonyService{Class: `X\XliffFileLoader`, Tags: tagged("translation.loader")}, "translation loader"},
		{"debug decorator by id", "debug.event_dispatcher", symbol.SymfonyService{Class: `X\EventDispatcher`, Tags: tagged("container.decorator")}, "debug"},
		{"Traceable decorator", "cache.app", symbol.SymfonyService{Class: `Symfony\Component\Cache\Adapter\TraceableAdapter`, Tags: tagged("container.decorator")}, "debug"},
		// A decorator in production code runs during the request it decorates
		{"other decorator", "app.cached_repository", symbol.SymfonyService{Class: `App\CachedRepository`, Tags: tagged("container.decorator")}, ""},
		// Without the decorator tag, the debug. prefix alone proves nothing
		{"debug id without decoration", "debug.file_link_formatter", symbol.SymfonyService{Class: `X\FileLinkFormatter`}, ""},
		{"untagged service", "router", symbol.SymfonyService{Class: `X\Router`, Tags: []any{}}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := outOfRequestCategory(tt.id, tt.def); got != tt.want {
				t.Errorf("outOfRequestCategory(%q) = %q, want %q", tt.id, got, tt.want)
			}
		})
	}
}

func TestOutOfRequestFiles_KeepsFilesThatAlsoRunDuringARequest(t *testing.T) {
	cfg := config.Config{NoAgent: true}
	aud := auditor.NewAuditor(cfg)
	bridge := auditor.NewSymfonyBridge(t.TempDir(), "bin/console", cfg)
	bridge.Container = &symbol.SymfonyContainer{Definitions: map[string]symbol.SymfonyService{
		"app.command":        {Class: `App\ReportCommand`, Shared: true, Tags: tagged("console.command")},
		"app.shared_command": {Class: `App\SharedCommand`, Shared: true, Tags: tagged("console.command")},
		// The same class also backs a service that runs during a request
		"app.shared_service": {Class: `App\SharedCommand`, Shared: true},
		// A skipped (non-shared) definition must not keep its class in the request
		"app.prototype": {Class: `App\ReportCommand`, Shared: false},
		// A file declaring a command and a request service is not folded
		"app.mixed_command": {Class: `App\MixedCommand`, Shared: true, Tags: tagged("console.command")},
		"app.mixed_service": {Class: `App\MixedService`, Shared: true},
		// Several reasons for one file: the choice does not depend on the map order
		"app.warmer":  {Class: `App\Warmer`, Shared: true, Tags: tagged("kernel.cache_warmer")},
		"app.clearer": {Class: `App\Clearer`, Shared: true, Tags: tagged("kernel.cache_clearer")},
	}}
	bridge.ClassToFile = map[string]string{
		`App\ReportCommand`: "/app/src/ReportCommand.php",
		`App\SharedCommand`: "/app/src/SharedCommand.php",
		`App\MixedCommand`:  "/app/src/Mixed.php",
		`App\MixedService`:  "/app/src/Mixed.php",
		`App\Warmer`:        "/app/src/Cache.php",
		`App\Clearer`:       "/app/src/Cache.php",
	}
	aud.Symfony = bridge

	got := outOfRequestFiles(aud)
	// The paths are cleaned, which uses the OS separator
	want := map[string]string{
		filepath.Clean("/app/src/ReportCommand.php"): "console",
		filepath.Clean("/app/src/Cache.php"):         "cache clearer",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("outOfRequestFiles() = %v, want %v", got, want)
	}
}

func TestCollectFiles_MarksOutOfRequestServices(t *testing.T) {
	cfg := config.Config{NoAgent: true}
	aud := auditor.NewAuditor(cfg)
	root := t.TempDir()
	bridge := auditor.NewSymfonyBridge(root, "bin/console", cfg)
	bridge.Container = &symbol.SymfonyContainer{Definitions: map[string]symbol.SymfonyService{
		"app.command": {Class: `App\ReportCommand`, Shared: true, Tags: tagged("console.command")},
		"app.service": {Class: `App\Service`, Shared: true, Tags: tagged("kernel.reset")},
	}}
	bridge.ClassToFile = map[string]string{
		`App\ReportCommand`: root + "/src/ReportCommand.php",
		`App\Service`:       root + "/src/Service.php",
	}
	aud.Symfony = bridge

	got := make(map[string]string)
	for _, item := range collectFiles(root, cfg, aud) {
		got[item.ServiceID] = item.OutOfRequest
	}
	want := map[string]string{"app.command": "console", "app.service": ""}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("collected out-of-request reasons = %v, want %v", got, want)
	}
}

func TestMarkOutOfRequest_KernelBootMethodsOnly(t *testing.T) {
	kernel := `Symfony\Component\HttpKernel\Kernel`
	extends := func(class, ancestor string) bool {
		return class == ancestor || (class == `App\Kernel` && ancestor == kernel)
	}
	results := []symbol.AuditStatus{
		{ServiceID: "app.command", OutOfRequest: "console", Findings: []symbol.Finding{{ContextClass: `App\ReportCommand`, ContextMethod: "execute"}}},
		{ServiceID: "Inherited/" + kernel, Findings: []symbol.Finding{
			{ContextClass: kernel, ContextMethod: "initializeContainer"},
			{ContextClass: `Symfony\Bundle\FrameworkBundle\Kernel\MicroKernelTrait`, ContextMethod: "registerContainerConfiguration"},
			// These run in the worker: boot() resets the services of a booted kernel on every request
			{ContextClass: kernel, ContextMethod: "boot"},
			{ContextClass: kernel, ContextMethod: "handle"},
			{ContextClass: kernel, ContextMethod: "reboot"},
			{ContextClass: kernel, ContextMethod: "shutdown"},
			// A method of the same name in another class is not the kernel boot
			{ContextClass: `App\Container`, ContextMethod: "initializeContainer"},
			// The application kernel extends the Symfony one
			{ContextClass: `App\Kernel`, ContextMethod: "configureContainer"},
			// Another class named Kernel is not the Symfony kernel
			{ContextClass: `App\Rendering\Kernel`, ContextMethod: "build"},
			// A property also written in handle() changes during requests
			{ContextClass: kernel, ContextMethod: "build", AlsoMethods: []string{"handle"}},
			{ContextClass: kernel, ContextMethod: "build", AlsoMethods: []string{"configureContainer"}},
		}},
	}
	markOutOfRequest(results, extends)

	var got []string
	for _, res := range results {
		for _, f := range res.Findings {
			got = append(got, f.ContextMethod+"="+f.OutOfRequest)
		}
	}
	want := []string{
		"execute=console",
		"initializeContainer=kernel boot",
		"registerContainerConfiguration=kernel boot",
		"boot=", "handle=", "reboot=", "shutdown=",
		"initializeContainer=",
		"configureContainer=kernel boot",
		"build=",
		"build=", "build=kernel boot",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("marked findings = %v, want %v", got, want)
	}

	// The kernel rule only applies to Symfony
	laravel := []symbol.AuditStatus{{Findings: []symbol.Finding{{ContextClass: kernel, ContextMethod: "initializeContainer"}}}}
	markOutOfRequest(laravel, nil)
	if laravel[0].Findings[0].OutOfRequest != "" {
		t.Errorf("kernel boot rule applied outside Symfony")
	}
}

func TestFoldOutOfRequest_StatusOnlyCountsRequestCode(t *testing.T) {
	results := []symbol.AuditStatus{
		{Status: "❌ KO", Findings: []symbol.Finding{{Severity: "ERROR", OutOfRequest: "console"}}},
		{Status: "❌ KO", Findings: []symbol.Finding{{Severity: "ERROR", OutOfRequest: "kernel boot"}, {Severity: "WARNING"}}},
		{Status: "❌ KO", Findings: []symbol.Finding{{Severity: "ERROR"}}},
		{Status: "❌ ERROR"},
	}
	foldOutOfRequest(results)

	var got []string
	for _, res := range results {
		got = append(got, res.Status)
	}
	want := []string{"✅ OK", "⚠️  WARN", "❌ KO", "❌ ERROR"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("statuses = %q, want %q", got, want)
	}
}

func TestFoldsOutOfRequest(t *testing.T) {
	tests := []struct {
		output  string
		showAll bool
		want    bool
	}{
		{"cli", false, true},
		{"", false, true},
		{"cli", true, false},
		{"json", false, false},
		{"llm", false, false},
	}
	for _, tt := range tests {
		if got := foldsOutOfRequest(config.Config{OutputFormat: tt.output, ShowAll: tt.showAll}); got != tt.want {
			t.Errorf("foldsOutOfRequest(output=%q, showAll=%v) = %v, want %v", tt.output, tt.showAll, got, tt.want)
		}
	}
}

type foldingReporter struct {
	mockReporter
	printed          []symbol.Finding
	foldedCount      int
	foldedCategories []string
}

func (r *foldingReporter) PrintFindings(res symbol.AuditStatus, _ string, _ bool) {
	r.printed = append(r.printed, res.Findings...)
}

func (r *foldingReporter) PrintFolded(count int, categories []string) {
	r.foldedCount = count
	r.foldedCategories = categories
}

func TestReportAllFindings_FoldsOutOfRequestFindings(t *testing.T) {
	results := []symbol.AuditStatus{
		{FilePath: "/app/vendor/x/Command.php", Findings: []symbol.Finding{{Message: "command", OutOfRequest: "console"}}},
		{FilePath: "/app/vendor/x/Kernel.php", Findings: []symbol.Finding{
			{Message: "boot", OutOfRequest: "kernel boot"},
			{Message: "handle"},
			// Baseline-ignored findings are not counted as folded
			{Message: "ignored", OutOfRequest: "kernel boot", Ignored: true},
		}},
		{FilePath: "/app/src/Service.php", Findings: []symbol.Finding{{Message: "service"}}},
	}

	rep := &foldingReporter{}
	reportAllFindings(rep, results, "/app", true)
	var printed []string
	for _, f := range rep.printed {
		printed = append(printed, f.Message)
	}
	if want := []string{"service", "handle"}; !reflect.DeepEqual(printed, want) {
		t.Errorf("printed findings = %v, want %v", printed, want)
	}
	if rep.foldedCount != 2 || !reflect.DeepEqual(rep.foldedCategories, []string{"console", "kernel boot"}) {
		t.Errorf("folded notice = %d %v, want 2 [console kernel boot]", rep.foldedCount, rep.foldedCategories)
	}
	// Folding must not change the results themselves (baseline, JSON)
	if len(results[1].Findings) != 3 {
		t.Errorf("reportAllFindings modified the results: %+v", results[1].Findings)
	}

	all := &foldingReporter{}
	reportAllFindings(all, results, "/app", false)
	if len(all.printed) != 5 || all.foldedCount != 0 {
		t.Errorf("--show-all printed %d findings and a folded notice of %d, want 5 and none", len(all.printed), all.foldedCount)
	}
}

func TestGenerateBaselineFile_SkipsOutOfRequestUnlessShowAll(t *testing.T) {
	root := t.TempDir()
	cmdFile := filepath.Join(root, "src", "Command", "SeedCommand.php")
	kernelFile := filepath.Join(root, "src", "Kernel.php")
	svcFile := filepath.Join(root, "src", "Service.php")

	results := []symbol.AuditStatus{
		{
			FilePath:     cmdFile,
			OutOfRequest: "console",
			Findings: []symbol.Finding{
				{Rule: symbol.RuleStateMutation, Message: "Mutation of state 'mode' in SeedCommand::initialize()", Line: 18, OutOfRequest: "console"},
			},
		},
		{
			FilePath: kernelFile,
			Findings: []symbol.Finding{
				{Rule: symbol.RuleStateMutation, Message: "Mutation of state 'built' in Kernel::configureContainer()", Line: 25, OutOfRequest: kernelBootCategory},
				{Rule: symbol.RuleStateMutation, Message: "Mutation of state 'lastRequest' in Kernel::handle()", Line: 42},
			},
		},
		{
			FilePath: svcFile,
			Findings: []symbol.Finding{
				{Rule: symbol.RuleStateMutation, Message: "Mutation of state 'items' in Service::add()", Line: 14},
			},
		},
	}

	defaultPath := filepath.Join(root, "igor-baseline.json")
	if err := generateBaselineFile(root, config.Config{BaselinePath: defaultPath}, results); err != nil {
		t.Fatalf("generateBaselineFile default failed: %v", err)
	}

	baseline, err := config.LoadBaseline(defaultPath)
	if err != nil {
		t.Fatalf("LoadBaseline failed: %v", err)
	}

	if _, exists := baseline.Files[filepath.FromSlash("src/Command/SeedCommand.php")]; exists {
		t.Errorf("expected out-of-request console command to be omitted from default baseline, got %+v", baseline.Files)
	}
	kernelEntries := baseline.Files[filepath.FromSlash("src/Kernel.php")]
	if len(kernelEntries) != 1 || kernelEntries[0].Line != 42 {
		t.Errorf("expected only in-request Kernel::handle() finding in default baseline, got %+v", kernelEntries)
	}
	if len(baseline.Files[filepath.FromSlash("src/Service.php")]) != 1 {
		t.Errorf("expected in-request Service finding in default baseline, got %+v", baseline.Files)
	}
	if stale := config.IdentifyStaleEntries(baseline, results, root); len(stale) != 0 {
		t.Errorf("generated baseline must pass --check-baseline with 0 stale entries, got %+v", stale)
	}

	showAllPath := filepath.Join(root, "igor-baseline-all.json")
	if err := generateBaselineFile(root, config.Config{BaselinePath: showAllPath, ShowAll: true}, results); err != nil {
		t.Fatalf("generateBaselineFile --show-all failed: %v", err)
	}
	allBaseline, err := config.LoadBaseline(showAllPath)
	if err != nil {
		t.Fatalf("LoadBaseline --show-all failed: %v", err)
	}
	if len(allBaseline.Files[filepath.FromSlash("src/Command/SeedCommand.php")]) != 1 {
		t.Errorf("expected console command finding with --show-all, got %+v", allBaseline.Files)
	}
	if len(allBaseline.Files[filepath.FromSlash("src/Kernel.php")]) != 2 {
		t.Errorf("expected both Kernel findings with --show-all, got %+v", allBaseline.Files)
	}
}

func TestGenerateBaselineFile_ReportsOmittedFindings(t *testing.T) {
	finding := func(category string) symbol.Finding {
		return symbol.Finding{Rule: symbol.RuleStateMutation, Message: "Mutation of state 'mode' in A::b()", Line: 1, OutOfRequest: category}
	}
	tests := []struct {
		name     string
		findings []symbol.Finding
		showAll  bool
		want     string
	}{
		{"several", []symbol.Finding{finding("profiler"), finding("console"), finding("")}, false, "2 findings left out: code that does not run during a request (console, profiler)"},
		{"single", []symbol.Finding{finding("console")}, false, "1 finding left out: code that does not run during a request (console)"},
		{"show-all", []symbol.Finding{finding("console")}, true, ""},
		{"nothing omitted", []symbol.Finding{finding("")}, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			results := []symbol.AuditStatus{{FilePath: filepath.Join(root, "A.php"), Findings: tt.findings}}

			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			stderr := os.Stderr
			os.Stderr = w
			genErr := generateBaselineFile(root, config.Config{BaselinePath: "igor-baseline.json", ShowAll: tt.showAll}, results)
			os.Stderr = stderr
			_ = w.Close()
			out, _ := io.ReadAll(r)
			if genErr != nil {
				t.Fatal(genErr)
			}

			if tt.want == "" && strings.Contains(string(out), "left out") {
				t.Errorf("unexpected omission notice:\n%s", out)
			}
			if !strings.Contains(string(out), tt.want) {
				t.Errorf("missing %q in:\n%s", tt.want, out)
			}
		})
	}
}
