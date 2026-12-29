package analyzer

import (
	"reflect"
	"testing"

	"github.com/igor-php/igor-php/pkg/symbol"
	sitter "github.com/tree-sitter/go-tree-sitter"
	php "github.com/tree-sitter/tree-sitter-php/bindings/go"
)

func visitContainerCalls(t *testing.T, body, framework string) ([]string, []symbol.Finding) {
	t.Helper()
	content := []byte("<?php\nnamespace App;\nuse Illuminate\\Support\\Facades\\View;\nclass Page {\n    private array $seen = [];\n    public function show($id) {\n" + body + "\n    }\n}\n")
	p := sitter.NewParser()
	if err := p.SetLanguage(sitter.NewLanguage(php.LanguagePHP())); err != nil {
		t.Fatal(err)
	}
	tree := p.Parse(content, nil)
	defer tree.Close()
	engine := &mockEngine{
		facades:           map[string]string{`Illuminate\Support\Facades\View`: "view"},
		services:          map[string]string{"view": "Factory", "cache": "Cache", "auth": "Auth", "url": "Url", "app": "App"},
		methodReturnTypes: map[string]string{"Factory::make": "ViewPage", "Auth::guard": "Guard"},
	}
	v := NewVisitor(content, engine)
	v.SetFramework(framework)
	v.Walk(tree.RootNode())
	return engine.recordedCalls, v.Findings()
}

func TestContainerCalls(t *testing.T) {
	for _, tc := range []struct {
		body string
		want []string
	}{
		{`View::share('a', 1);`, []string{"Factory::share"}},
		{`View::make('a')->with('b');`, []string{"ViewPage::with", "Factory::make"}},
		{`view('a')->with('b');`, []string{"ViewPage::with", "Factory::make"}},
		{`\VIEW()->share('a', 1);`, []string{"Factory::share"}},
		{`(app('view'))->share('a', 1);`, []string{"Factory::share"}},
		{`app(name: 'view')->share('a', 1);`, []string{"Factory::share"}},
		{`app()->make('view')?->share('a', 1);`, []string{"Factory::share", `Illuminate\Contracts\Foundation\Application::make`}},
		{`app(\Lib\Tool::class)->run();`, []string{`Lib\Tool::run`}},
		{`app(self::class)->show(1);`, []string{`App\Page::show`}},
		{`cache('a');`, []string{"Cache::get"}},
		{`cache(['a' => 1], 60);`, []string{"Cache::put"}},
		{`auth('api')->login();`, []string{"Guard::login", "Auth::guard"}},
		{`route('a');`, []string{"Url::route"}},
		{`$v = app('view'); $v->share('a', 1);`, []string{"Factory::share"}},
		{`$v ??= app('view'); $v->share('a', 1);`, []string{"Factory::share"}},
		{`$v = app('view'); $f = fn () => $v->share('a', 1);`, []string{"Factory::share"}},
		// Nothing tells the service, or the variable no longer holds it
		{`cache();`, nil},
		{`app($id)->run();`, nil},
		{`app($id::class)->run();`, nil},
		{`app('unknown')->run();`, nil},
		{`$c = view(...);`, nil},
		{`$v = app('view'); $v = other(); $v->share('a', 1);`, nil},
		{`$v = app('view'); $f = function ($v) { $v->share('a', 1); };`, nil},
		{`$f = function () { $v = app('view'); }; $v->share('a', 1);`, nil},
		{`$id::share('a', 1); Other::share('a', 1);`, nil},
	} {
		calls, _ := visitContainerCalls(t, tc.body, FrameworkLaravel)
		var want []string
		for _, callee := range tc.want {
			want = append(want, `App\Page::show -> `+callee)
		}
		if !reflect.DeepEqual(calls, want) {
			t.Errorf("%s\n got %v\nwant %v", tc.body, calls, want)
		}
		if calls, _ := visitContainerCalls(t, tc.body, "Symfony"); len(calls) != 0 {
			t.Errorf("%s: recorded %v outside Laravel", tc.body, calls)
		}
	}
}

// Finding the service behind a call only feeds the reachability: the findings stay the same.
func TestContainerCalls_NeverChangeTheFindings(t *testing.T) {
	const body = `
		$v = app('view');
		$v->setTheme('dark');
		$this->seen[] = $v;
		$this->tool = app('view');
		$this->tool->setTheme('dark');
		View::setTheme('dark');`
	_, laravel := visitContainerCalls(t, body, FrameworkLaravel)
	_, plain := visitContainerCalls(t, body, "")
	if len(laravel) == 0 || len(laravel) != len(plain) {
		t.Fatalf("got %d findings on Laravel, %d without a framework", len(laravel), len(plain))
	}
	for i := range laravel {
		if laravel[i].Rule != plain[i].Rule || laravel[i].Line != plain[i].Line {
			t.Errorf("finding %d: got %s line %d, want %s line %d", i, laravel[i].Rule, laravel[i].Line, plain[i].Rule, plain[i].Line)
		}
	}
}
