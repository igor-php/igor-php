package main

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/igor-php/igor-php/internal/auditor"
	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

func uses(ids ...string) []any {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = map[string]any{"type": "service", "id": id}
	}
	return args
}

// Symfony inlines a private service into the only one using it: it runs when its owner does.
func TestOutOfRequestFiles_FoldsWhatOnlyACommandOwns(t *testing.T) {
	cfg := config.Config{NoAgent: true}
	aud := auditor.NewAuditor(cfg)
	bridge := auditor.NewSymfonyBridge(t.TempDir(), "bin/console", cfg)
	bridge.Container = &symbol.SymfonyContainer{Definitions: map[string]symbol.SymfonyService{
		"app.install":         {Class: `App\InstallCommand`, Shared: true, Tags: tagged("console.command"), Arguments: uses(`inlined.App\Setup.1`, "app.private", `inlined.App\Twice.9`)},
		`inlined.App\Setup.1`: {Class: `App\Setup`, Shared: true, Arguments: uses(`inlined.App\Step.2`)},
		`inlined.App\Step.2`:  {Class: `App\Step`, Shared: true},
		// The same inlined service, used by a command and a controller
		`inlined.App\Twice.9`:                        {Class: `App\Twice`, Shared: true},
		"app.private":                                {Class: `App\NotInlined`, Shared: true},
		"app.controller":                             {Class: `App\Controller`, Shared: true, Arguments: uses(`inlined.App\Helper.3`, `inlined.App\Both.4`, `inlined.App\Twice.9`)},
		`inlined.App\Helper.3`:                       {Class: `App\Helper`, Shared: true},
		`inlined.App\Both.4`:                         {Class: `App\Both`, Shared: true},
		"app.other_command":                          {Class: `App\OtherCommand`, Shared: true, Tags: tagged("console.command"), Arguments: uses(`inlined.App\Both.5`)},
		`inlined.App\Both.5`:                         {Class: `App\Both`, Shared: true},
		`inlined.App\Orphan.6`:                       {Class: `App\Orphan`, Shared: true},
		"debug.dispatcher":                           {Class: `App\DebugDispatcher`, Shared: true, Tags: tagged("container.decorator"), Arguments: uses(`inlined.App\Dispatcher.7`)},
		`inlined.App\Dispatcher.7`:                   {Class: `App\Dispatcher`, Shared: true},
		"console.command.messenger_consume_messages": {Class: `Symfony\Component\Messenger\Command\ConsumeMessagesCommand`, Shared: true, Tags: tagged("console.command"), Arguments: uses(`inlined.App\Bus.8`)},
		`inlined.App\Bus.8`:                          {Class: `App\Bus`, Shared: true},
	}}
	bridge.ClassToFile = map[string]string{}
	for _, class := range []string{"Setup", "Step", "NotInlined", "Helper", "Both", "Orphan", "Dispatcher", "Bus", "Twice"} {
		bridge.ClassToFile[`App\`+class] = "/app/src/" + class + ".php"
	}
	aud.Bridge = bridge

	got := outOfRequestFiles(aud)
	want := map[string]string{
		filepath.Clean("/app/src/Setup.php"): "console",
		filepath.Clean("/app/src/Step.php"):  "console",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("outOfRequestFiles() = %v, want %v", got, want)
	}
}
