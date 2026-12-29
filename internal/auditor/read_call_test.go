package auditor

import (
	"strconv"
	"testing"

	"github.com/igor-php/igor-php/internal/analyzer"
	"github.com/igor-php/igor-php/internal/config"
	"github.com/igor-php/igor-php/pkg/symbol"
)

// auditedClass is a class as the auditor knows it once its file is audited, written by hand.
type auditedClass struct {
	// iface is set for an interface: shape.Interfaces are then the interfaces it extends
	iface   bool
	shape   analyzer.ClassShape
	parent  string
	methods map[string]analyzer.MethodState
	writes  map[int]analyzer.SourceMark
	calls   map[analyzer.SourceCall]analyzer.SourceMark
}

// auditorOf gives an auditor that has audited the classes.
func auditorOf(classes map[string]auditedClass) *Auditor {
	aud := NewAuditor(config.Config{})
	for name, class := range classes {
		if class.iface {
			aud.RecordInterface(name, class.shape.Interfaces)
			continue
		}
		aud.RecordClassShape(name, class.shape)
		if class.parent != "" {
			aud.RecordClassParent(name, class.parent)
		}
		for method, state := range class.methods {
			aud.RecordMethodState(name, method, state)
		}
		aud.RecordSourceMarks(name, analyzer.SourceMarks{Writes: class.writes, Calls: class.calls})
	}
	return aud
}

// implementing is the shape of a class implementing the interfaces.
func implementing(interfaces ...string) analyzer.ClassShape {
	return analyzer.ClassShape{Interfaces: interfaces}
}

// declaredType binds a call as a project without a container does: the type hint is all there is.
func declaredType(callee symbol.CallRef) boundClass {
	return boundClass{class: normalizeClassName(callee.Class)}
}

// quiet is a method that changes nothing by itself.
func quiet() analyzer.MethodState {
	return analyzer.MethodState{VariadicFrom: -1}
}

// writing is a method changing its object at each of the offsets.
func writing(changes ...int) analyzer.MethodState {
	state := quiet()
	state.Mutates = true
	state.Changes = changes
	return state
}

// changingParam is a method changing the object it receives as its first parameter.
func changingParam() analyzer.MethodState {
	state := quiet()
	state.MutatesArgs = true
	state.MutatedParams = []int{0}
	return state
}

// callingLeaf is a method calling Leaf::setY() on a dependency, at offset 5, with those arguments.
func callingLeaf(args analyzer.CallArgs) analyzer.MethodState {
	state := quiet()
	state.DepCalls = []analyzer.MethodCallRef{{Class: `App\Leaf`, Method: "setY", Mutator: true, Start: 5, Args: args}}
	return state
}

var (
	leafCall  = analyzer.SourceCall{Start: 5, Method: "sety"}
	ownState  = analyzer.CallArgs{Shared: []int{0}}
	firstArg  = analyzer.CallArgs{Params: [][]int{{0}}}
	noArgs    = analyzer.CallArgs{}
	rootState = []int{0}
)

func TestReadCall(t *testing.T) {
	// Mid::setX() calls Leaf::setY() at offset 5; what the rule made of that call varies
	mid := func(args analyzer.CallArgs, mark analyzer.SourceMark) auditedClass {
		class := auditedClass{methods: map[string]analyzer.MethodState{"setx": callingLeaf(args)}}
		if mark != 0 {
			class.calls = map[analyzer.SourceCall]analyzer.SourceMark{leafCall: mark}
			class.writes = map[int]analyzer.SourceMark{5: mark}
		}
		return class
	}
	leaf := func(state analyzer.MethodState) auditedClass {
		return auditedClass{methods: map[string]analyzer.MethodState{"sety": state}}
	}
	dep := func(state analyzer.MethodState, writes map[int]analyzer.SourceMark) map[string]auditedClass {
		return map[string]auditedClass{`App\Dep`: {methods: map[string]analyzer.MethodState{"setx": state}, writes: writes}}
	}

	cases := []struct {
		name    string
		classes map[string]auditedClass
		callee  symbol.CallRef
		want    callVerdict
	}{
		{
			"a method that changes nothing",
			dep(quiet(), nil),
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callSettled,
		},
		{
			"a write reported where it is made",
			dep(writing(10), map[int]analyzer.SourceMark{10: analyzer.SourceReported}),
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callSettled,
		},
		{
			"a write the rules leave alone on purpose",
			dep(writing(10), map[int]analyzer.SourceMark{10: analyzer.SourceExempt}),
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callSettled,
		},
		{
			"a write the developer vouches for",
			dep(writing(10), map[int]analyzer.SourceMark{10: analyzer.SourceAccepted}),
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callSettled,
		},
		{
			"a write nothing reports",
			dep(writing(10), nil),
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callChanges,
		},
		{
			"a finding for something else nearby settles nothing",
			dep(writing(10), map[int]analyzer.SourceMark{11: analyzer.SourceReported}),
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callChanges,
		},
		{
			"a finding from another reading of the file settles nothing",
			map[string]auditedClass{`App\Dep`: {
				methods: map[string]analyzer.MethodState{"setx": {Mutates: true, Changes: []int{10}, VariadicFrom: -1, Pass: 2}},
				writes:  map[int]analyzer.SourceMark{10: analyzer.SourceReported},
			}},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callChanges,
		},
		{
			"two writes, one of them reported",
			dep(writing(10, 20), map[int]analyzer.SourceMark{10: analyzer.SourceReported}),
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callChanges,
		},
		{
			"a change the summary could not locate",
			dep(analyzer.MethodState{Mutates: true, VariadicFrom: -1}, map[int]analyzer.SourceMark{10: analyzer.SourceReported}),
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callChanges,
		},
		{
			"the caller's own state, changed by the method",
			dep(changingParam(), nil),
			symbol.CallRef{Class: `App\Dep`, Method: "setX", SharedArgs: rootState}, callChanges,
		},
		{
			"an argument of the request, changed by the method",
			dep(changingParam(), nil),
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callSettled,
		},
		{
			"arguments igor cannot place, changed by the method",
			dep(changingParam(), nil),
			symbol.CallRef{Class: `App\Dep`, Method: "setX", UnknownArgs: true}, callChanges,
		},

		// One service further: Mid::setX() calls Leaf::setY(), which writes without reporting it
		{
			"a call further down that nothing reports",
			map[string]auditedClass{`App\Mid`: mid(noArgs, 0), `App\Leaf`: leaf(writing(10))},
			symbol.CallRef{Class: `App\Mid`, Method: "setX"}, callChanges,
		},
		{
			"a call further down that carries its own finding",
			map[string]auditedClass{`App\Mid`: mid(noArgs, analyzer.SourceReported), `App\Leaf`: leaf(writing(10))},
			symbol.CallRef{Class: `App\Mid`, Method: "setX"}, callSettled,
		},
		{
			"a call further down the rule leaves alone, into a write nothing reports",
			map[string]auditedClass{`App\Mid`: mid(noArgs, analyzer.SourceExempt), `App\Leaf`: leaf(writing(10))},
			symbol.CallRef{Class: `App\Mid`, Method: "setX"}, callChanges,
		},
		{
			"a call further down the rule leaves alone, into a write its class resets",
			map[string]auditedClass{
				`App\Mid`: mid(noArgs, analyzer.SourceExempt),
				`App\Leaf`: {
					methods: map[string]analyzer.MethodState{"sety": writing(10)},
					writes:  map[int]analyzer.SourceMark{10: analyzer.SourceExempt},
				},
			},
			symbol.CallRef{Class: `App\Mid`, Method: "setX"}, callSettled,
		},
		{
			"a finding for another call starting at the same place",
			map[string]auditedClass{
				`App\Mid`: {
					methods: map[string]analyzer.MethodState{"setx": callingLeaf(noArgs)},
					writes:  map[int]analyzer.SourceMark{5: analyzer.SourceReported},
					calls:   map[analyzer.SourceCall]analyzer.SourceMark{{Start: 5, Method: "setother"}: analyzer.SourceReported},
				},
				`App\Leaf`: leaf(writing(10)),
			},
			symbol.CallRef{Class: `App\Mid`, Method: "setX"}, callChanges,
		},

		// Mid::setX() hands its own state to Leaf::setY(), which changes it
		{
			"own state handed to a call nothing reports",
			map[string]auditedClass{`App\Mid`: mid(ownState, 0), `App\Leaf`: leaf(changingParam())},
			symbol.CallRef{Class: `App\Mid`, Method: "setX"}, callChanges,
		},
		{
			"own state handed to a call that carries its own finding",
			map[string]auditedClass{`App\Mid`: mid(ownState, analyzer.SourceReported), `App\Leaf`: leaf(changingParam())},
			symbol.CallRef{Class: `App\Mid`, Method: "setX"}, callSettled,
		},
		{
			"own state handed to a call the developer vouches for",
			map[string]auditedClass{`App\Mid`: mid(ownState, analyzer.SourceAccepted), `App\Leaf`: leaf(changingParam())},
			symbol.CallRef{Class: `App\Mid`, Method: "setX"}, callSettled,
		},
		{
			"own state handed to a call the rule leaves alone: nothing answers for that state",
			map[string]auditedClass{`App\Mid`: mid(ownState, analyzer.SourceExempt), `App\Leaf`: leaf(changingParam())},
			symbol.CallRef{Class: `App\Mid`, Method: "setX"}, callChanges,
		},

		// The caller's own state travels through Mid::setX() to Leaf::setY()
		{
			"the caller's state, changed below a call that carries its own finding",
			map[string]auditedClass{`App\Mid`: mid(firstArg, analyzer.SourceReported), `App\Leaf`: leaf(changingParam())},
			symbol.CallRef{Class: `App\Mid`, Method: "setX", SharedArgs: rootState}, callChanges,
		},
		{
			"an argument of the request, changed below a call that carries its own finding",
			map[string]auditedClass{`App\Mid`: mid(firstArg, analyzer.SourceReported), `App\Leaf`: leaf(changingParam())},
			symbol.CallRef{Class: `App\Mid`, Method: "setX"}, callSettled,
		},
		{
			"the caller's state, handed on by the leaf to a method changing it",
			map[string]auditedClass{
				`App\Mid`: mid(firstArg, analyzer.SourceReported),
				`App\Leaf`: {methods: map[string]analyzer.MethodState{
					"sety": {
						Mutates: true, Changes: []int{10}, VariadicFrom: -1,
						SelfCalls: []analyzer.MethodCallRef{{Method: "stamp", Args: firstArg}, {Method: "log", Args: noArgs}},
					},
					"stamp": changingParam(),
					"log":   writing(30),
				}},
			},
			symbol.CallRef{Class: `App\Mid`, Method: "setX", SharedArgs: rootState}, callChanges,
		},
		{
			"what the leaf keeps for itself, below a call that carries its own finding",
			map[string]auditedClass{
				`App\Mid`: mid(noArgs, analyzer.SourceReported),
				`App\Leaf`: {methods: map[string]analyzer.MethodState{
					"sety": {
						Mutates: true, Changes: []int{10}, VariadicFrom: -1,
						SelfCalls: []analyzer.MethodCallRef{{Method: "log", Args: noArgs}},
					},
					"log": writing(30),
				}},
			},
			symbol.CallRef{Class: `App\Mid`, Method: "setX"}, callSettled,
		},

		// Mid::setX() calls a setter on a class igor does not audit
		{
			"a setter igor cannot read, further down, that nothing reports",
			map[string]auditedClass{`App\Mid`: mid(noArgs, 0)},
			symbol.CallRef{Class: `App\Mid`, Method: "setX"}, callChanges,
		},
		{
			"a setter igor cannot read, further down, with its own finding",
			map[string]auditedClass{`App\Mid`: mid(noArgs, analyzer.SourceReported)},
			symbol.CallRef{Class: `App\Mid`, Method: "setX"}, callSettled,
		},
		{
			"the caller's state handed to a setter igor cannot read",
			map[string]auditedClass{`App\Mid`: mid(firstArg, analyzer.SourceReported)},
			symbol.CallRef{Class: `App\Mid`, Method: "setX", SharedArgs: rootState}, callChanges,
		},

		// The called method itself cannot be read
		{
			"a class igor does not audit",
			map[string]auditedClass{},
			symbol.CallRef{Class: `App\Unknown`, Method: "setX"}, callUnread,
		},
		{
			"an abstract class",
			map[string]auditedClass{`App\Dep`: {shape: analyzer.ClassShape{Abstract: true}, methods: map[string]analyzer.MethodState{"setx": quiet()}}},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callUnread,
		},
		{
			"a method that may come from a trait igor does not audit",
			map[string]auditedClass{`App\Dep`: {shape: analyzer.ClassShape{Traits: []string{`Vendor\Trait`}}}},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callUnread,
		},
		{
			"a method inherited from a class igor does not audit",
			map[string]auditedClass{`App\Dep`: {parent: `Vendor\Base`}},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callUnread,
		},
		{
			"an interface nothing igor audits implements",
			map[string]auditedClass{`App\Contract`: {iface: true}},
			symbol.CallRef{Class: `App\Contract`, Method: "setX"}, callUnread,
		},
		{
			"an interface one of its implementations cannot be read for",
			map[string]auditedClass{
				`App\Dep`:   {shape: implementing(`App\Contract`), methods: map[string]analyzer.MethodState{"setx": quiet()}},
				`App\Other`: {shape: analyzer.ClassShape{Traits: []string{`Vendor\Trait`}, Interfaces: []string{`App\Contract`}}},
			},
			symbol.CallRef{Class: `App\Contract`, Method: "setX"}, callUnread,
		},
		{
			"a method a subclass igor cannot read may override",
			map[string]auditedClass{
				`App\Dep`:   {methods: map[string]analyzer.MethodState{"setx": quiet()}},
				`App\Child`: {parent: `App\Dep`, shape: analyzer.ClassShape{Traits: []string{`Vendor\Trait`}}},
			},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callOverridden,
		},

		// Audited traits: class own method > trait method > parent method
		{
			"a stateless method declared in an audited trait",
			map[string]auditedClass{
				`App\QuietTrait`: {shape: analyzer.ClassShape{Trait: true}, methods: map[string]analyzer.MethodState{"setx": quiet()}},
				`App\Dep`:        {shape: analyzer.ClassShape{Traits: []string{`App\QuietTrait`}}},
			},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callSettled,
		},
		{
			"a write in an audited trait, reported there",
			map[string]auditedClass{
				`App\StatefulTrait`: {
					shape:   analyzer.ClassShape{Trait: true},
					methods: map[string]analyzer.MethodState{"setx": writing(10)},
					writes:  map[int]analyzer.SourceMark{10: analyzer.SourceReported},
				},
				`App\Dep`: {shape: analyzer.ClassShape{Traits: []string{`App\StatefulTrait`}}},
			},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callSettled,
		},
		{
			"a write in an audited trait that nothing reports",
			map[string]auditedClass{
				`App\StatefulTrait`: {
					shape:   analyzer.ClassShape{Trait: true},
					methods: map[string]analyzer.MethodState{"setx": writing(10)},
				},
				`App\Dep`: {shape: analyzer.ClassShape{Traits: []string{`App\StatefulTrait`}}},
			},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callChanges,
		},
		{
			"a stateless parent method on a class using a harmless audited trait",
			map[string]auditedClass{
				`App\Base`:        {methods: map[string]analyzer.MethodState{"setx": quiet()}},
				`App\HelperTrait`: {shape: analyzer.ClassShape{Trait: true}, methods: map[string]analyzer.MethodState{"format": quiet()}},
				`App\Dep`:         {parent: `App\Base`, shape: analyzer.ClassShape{Traits: []string{`App\HelperTrait`}}},
			},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callSettled,
		},
		{
			"a class method overrides a stateful trait method",
			map[string]auditedClass{
				`App\StatefulTrait`: {shape: analyzer.ClassShape{Trait: true}, methods: map[string]analyzer.MethodState{"setx": writing(10)}},
				`App\Dep`:           {shape: analyzer.ClassShape{Traits: []string{`App\StatefulTrait`}}, methods: map[string]analyzer.MethodState{"setx": quiet()}},
			},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callSettled,
		},
		{
			"a trait method overrides a stateless parent method",
			map[string]auditedClass{
				`App\Base`:          {methods: map[string]analyzer.MethodState{"setx": quiet()}},
				`App\StatefulTrait`: {shape: analyzer.ClassShape{Trait: true}, methods: map[string]analyzer.MethodState{"setx": writing(10)}},
				`App\Dep`:           {parent: `App\Base`, shape: analyzer.ClassShape{Traits: []string{`App\StatefulTrait`}}},
			},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callChanges,
		},
		{
			"insteadof picks the stateless trait over the stateful one",
			map[string]auditedClass{
				`App\QuietTrait`:    {shape: analyzer.ClassShape{Trait: true}, methods: map[string]analyzer.MethodState{"setx": quiet()}},
				`App\StatefulTrait`: {shape: analyzer.ClassShape{Trait: true}, methods: map[string]analyzer.MethodState{"setx": writing(10)}},
				`App\Dep`: {shape: analyzer.ClassShape{
					Traits:    []string{`App\QuietTrait`, `App\StatefulTrait`},
					Insteadof: map[string]string{"setx": `App\QuietTrait`},
				}},
			},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callSettled,
		},
		{
			"as alias exposes the stateful trait method under a new name",
			map[string]auditedClass{
				`App\QuietTrait`:    {shape: analyzer.ClassShape{Trait: true}, methods: map[string]analyzer.MethodState{"setx": quiet()}},
				`App\StatefulTrait`: {shape: analyzer.ClassShape{Trait: true}, methods: map[string]analyzer.MethodState{"setx": writing(10)}},
				`App\Dep`: {shape: analyzer.ClassShape{
					Traits:    []string{`App\QuietTrait`, `App\StatefulTrait`},
					Insteadof: map[string]string{"setx": `App\QuietTrait`},
					Aliases:   map[string]analyzer.TraitMethod{"setbuffered": {Trait: `App\StatefulTrait`, Method: "setx"}},
				}},
			},
			symbol.CallRef{Class: `App\Dep`, Method: "setBuffered"}, callChanges,
		},
		{
			"a subclass using a harmless audited trait does not hide the parent method",
			map[string]auditedClass{
				`App\HelperTrait`: {shape: analyzer.ClassShape{Trait: true}, methods: map[string]analyzer.MethodState{"format": quiet()}},
				`App\Dep`:         {methods: map[string]analyzer.MethodState{"setx": quiet()}},
				`App\Child`:       {parent: `App\Dep`, shape: analyzer.ClassShape{Traits: []string{`App\HelperTrait`}}},
			},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callSettled,
		},
		{
			"a subclass trait overriding a helper called by the parent method",
			map[string]auditedClass{
				`App\NoisyTrait`: {shape: analyzer.ClassShape{Trait: true}, methods: map[string]analyzer.MethodState{"touch": writing(10)}},
				`App\Dep`: {methods: map[string]analyzer.MethodState{
					"setx": {VariadicFrom: -1, SelfCalls: []analyzer.MethodCallRef{{Method: "touch"}}}, "touch": quiet(),
				}},
				`App\Child`: {parent: `App\Dep`, shape: analyzer.ClassShape{Traits: []string{`App\NoisyTrait`}}},
			},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callChanges,
		},

		// The object may be any audited class of the declared type: each one is read
		{
			"an interface whose only implementation changes nothing",
			map[string]auditedClass{`App\Dep`: {shape: implementing(`App\Contract`), methods: map[string]analyzer.MethodState{"setx": quiet()}}},
			symbol.CallRef{Class: `App\Contract`, Method: "setX"}, callSettled,
		},
		{
			"an interface whose only implementation reports its write",
			map[string]auditedClass{`App\Dep`: {
				shape: implementing(`App\Contract`), methods: map[string]analyzer.MethodState{"setx": writing(10)},
				writes: map[int]analyzer.SourceMark{10: analyzer.SourceReported},
			}},
			symbol.CallRef{Class: `App\Contract`, Method: "setX"}, callSettled,
		},
		{
			"an interface whose only implementation makes a change nothing reports",
			map[string]auditedClass{`App\Dep`: {shape: implementing(`App\Contract`), methods: map[string]analyzer.MethodState{"setx": writing(10)}}},
			symbol.CallRef{Class: `App\Contract`, Method: "setX"}, callChanges,
		},
		{
			"an interface with two implementations, one making a change nothing reports",
			map[string]auditedClass{
				`App\Dep`:   {shape: implementing(`App\Contract`), methods: map[string]analyzer.MethodState{"setx": quiet()}},
				`App\Other`: {shape: implementing(`App\Contract`), methods: map[string]analyzer.MethodState{"setx": writing(10)}},
			},
			symbol.CallRef{Class: `App\Contract`, Method: "setX"}, callChanges,
		},
		{
			"an interface implemented through an interface extending it",
			map[string]auditedClass{
				`App\Contract`: {iface: true},
				`App\Narrower`: {iface: true, shape: implementing(`App\Contract`)},
				`App\Dep`:      {shape: implementing(`App\Narrower`), methods: map[string]analyzer.MethodState{"setx": writing(10)}},
			},
			symbol.CallRef{Class: `App\Contract`, Method: "setX"}, callChanges,
		},
		{
			"an interface implemented by the parent of a class",
			map[string]auditedClass{
				`App\Dep`:   {shape: implementing(`App\Contract`), methods: map[string]analyzer.MethodState{"setx": quiet()}},
				`App\Child`: {parent: `App\Dep`, methods: map[string]analyzer.MethodState{"setx": writing(10)}},
			},
			symbol.CallRef{Class: `App\Contract`, Method: "setX"}, callChanges,
		},
		{
			"an abstract class whose subclass changes nothing",
			map[string]auditedClass{
				`App\Dep`:   {shape: analyzer.ClassShape{Abstract: true}, methods: map[string]analyzer.MethodState{"setx": quiet()}},
				`App\Child`: {parent: `App\Dep`},
			},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callSettled,
		},
		{
			"an abstract class whose subclass makes a change nothing reports",
			map[string]auditedClass{
				`App\Dep`:   {shape: analyzer.ClassShape{Abstract: true}, methods: map[string]analyzer.MethodState{"setx": quiet()}},
				`App\Child`: {parent: `App\Dep`, methods: map[string]analyzer.MethodState{"setx": writing(10)}},
			},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callChanges,
		},
		{
			"a method a subclass overrides with nothing to report",
			map[string]auditedClass{
				`App\Dep`:   {methods: map[string]analyzer.MethodState{"setx": quiet()}},
				`App\Child`: {parent: `App\Dep`, methods: map[string]analyzer.MethodState{"setx": quiet()}},
			},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callSettled,
		},
		{
			"a method a subclass overrides, reporting its write",
			map[string]auditedClass{
				`App\Dep`: {methods: map[string]analyzer.MethodState{"setx": quiet()}},
				`App\Child`: {
					parent: `App\Dep`, methods: map[string]analyzer.MethodState{"setx": writing(10)},
					writes: map[int]analyzer.SourceMark{10: analyzer.SourceReported},
				},
			},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callSettled,
		},
		{
			"a method a subclass overrides with a change nothing reports",
			map[string]auditedClass{
				`App\Dep`:   {methods: map[string]analyzer.MethodState{"setx": quiet()}},
				`App\Child`: {parent: `App\Dep`, methods: map[string]analyzer.MethodState{"setx": writing(10)}},
			},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callChanges,
		},
		{
			"a helper a subclass overrides with a change nothing reports",
			map[string]auditedClass{
				`App\Dep`: {methods: map[string]analyzer.MethodState{
					"setx": {VariadicFrom: -1, SelfCalls: []analyzer.MethodCallRef{{Method: "touch"}}}, "touch": quiet(),
				}},
				`App\Child`: {parent: `App\Dep`, methods: map[string]analyzer.MethodState{"touch": writing(10)}},
			},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callChanges,
		},
		{
			"a helper a subclass overrides with nothing to report",
			map[string]auditedClass{
				`App\Dep`: {methods: map[string]analyzer.MethodState{
					"setx": {VariadicFrom: -1, SelfCalls: []analyzer.MethodCallRef{{Method: "touch"}}}, "touch": quiet(),
				}},
				`App\Child`: {parent: `App\Dep`, methods: map[string]analyzer.MethodState{"touch": quiet()}},
			},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callSettled,
		},

		// Further down, a method igor cannot read is a finding of its own, not a name it goes by
		{
			"a helper that may come from a trait igor does not audit, called by the method",
			map[string]auditedClass{`App\Dep`: {
				shape: analyzer.ClassShape{Traits: []string{`Vendor\Trait`}},
				methods: map[string]analyzer.MethodState{"setx": {
					VariadicFrom: -1, SelfCalls: []analyzer.MethodCallRef{{Method: "touch"}},
				}},
			}},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callChanges,
		},
		{
			"an abstract dependency, called by the method under any name",
			map[string]auditedClass{
				`App\Dep`: {methods: map[string]analyzer.MethodState{"setx": {
					VariadicFrom: -1, DepCalls: []analyzer.MethodCallRef{{Class: `App\Base`, Method: "notify", Start: 5}},
				}}},
				`App\Base`: {shape: analyzer.ClassShape{Abstract: true}},
			},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callChanges,
		},
		{
			"a parent:: call without a parent",
			map[string]auditedClass{`App\Dep`: {methods: map[string]analyzer.MethodState{"setx": {
				VariadicFrom: -1, ParentCalls: []analyzer.MethodCallRef{{Method: "setX"}},
			}}}},
			symbol.CallRef{Class: `App\Dep`, Method: "setX"}, callChanges,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			aud := auditorOf(c.classes)

			got := aud.readCall(&c.callee, declaredType(c.callee), aud.sourceMarks)

			if got != c.want {
				t.Errorf("got verdict %d, want %d", got, c.want)
			}
		})
	}
}

// Past maxStateNodes methods, the search gives up: the finding stays.
func TestReadCall_GivesUpOnAnEndlessChain(t *testing.T) {
	methods := map[string]analyzer.MethodState{}
	for i := 0; i <= maxStateNodes+1; i++ {
		state := quiet()
		state.SelfCalls = []analyzer.MethodCallRef{{Method: "step" + strconv.Itoa(i+1)}}
		methods["step"+strconv.Itoa(i)] = state
	}
	aud := auditorOf(map[string]auditedClass{`App\Dep`: {methods: methods}})
	callee := symbol.CallRef{Class: `App\Dep`, Method: "step0"}

	got := aud.readCall(&callee, declaredType(callee), aud.sourceMarks)

	if got != callChanges {
		t.Errorf("got verdict %d, want the finding kept (%d)", got, callChanges)
	}
}

// A fluent chain is reported once, as its worst link: an error is not hidden behind the warning
// of the link igor could not read.
func TestResolveDependencyMutations_FluentChainKeepsItsWorstLink(t *testing.T) {
	link := func(callee *symbol.CallRef) symbol.Finding {
		return symbol.Finding{
			Rule: symbol.RuleSingletonMutation, Severity: "ERROR", Line: 12, ContextClass: `App\Listener`, ContextMethod: "onRequest",
			Message: "Mutation detected on an injected dependency ($this->context). Risk of State Leak in a worker.", Callee: callee,
		}
	}
	unread := &symbol.CallRef{Class: `App\Unknown`, Method: "setHost"}
	for name, findings := range map[string][]symbol.Finding{
		"unread link first": {link(unread), link(nil)},
		"unread link last":  {link(nil), link(unread)},
	} {
		results := []symbol.AuditStatus{{Findings: findings}}

		NewAuditor(config.Config{}).ResolveDependencyMutations(results)

		if got := results[0].Findings; len(got) != 1 || got[0].Severity != "ERROR" {
			t.Errorf("%s: want the chain reported once as an error, got %+v", name, got)
		}
	}
}

// A chain whose only link is one igor could not read is a warning.
func TestResolveDependencyMutations_UnreadChainIsAWarning(t *testing.T) {
	finding := symbol.Finding{
		Rule: symbol.RuleSingletonMutation, Severity: "ERROR", Line: 12, ContextClass: `App\Listener`, ContextMethod: "onRequest",
		Message: "Mutation detected on an injected dependency ($this->context). Risk of State Leak in a worker.",
		Callee:  &symbol.CallRef{Class: `App\Unknown`, Method: "setHost"},
	}
	results := []symbol.AuditStatus{{Findings: []symbol.Finding{finding}}}

	changed := NewAuditor(config.Config{}).ResolveDependencyMutations(results)

	if got := results[0].Findings; !changed || len(got) != 1 || got[0].Severity != "WARNING" {
		t.Errorf("want one warning and a change reported, got changed=%v %+v", changed, got)
	}
}

// A subclass igor cannot read is named as the reason: igor did read the method.
func TestResolveDependencyMutations_OverriddenCallExplainsItself(t *testing.T) {
	aud := auditorOf(map[string]auditedClass{
		`App\Dep`:   {methods: map[string]analyzer.MethodState{"setx": quiet()}},
		`App\Child`: {parent: `App\Dep`, shape: analyzer.ClassShape{Traits: []string{`Vendor\Trait`}}},
	})
	results := []symbol.AuditStatus{{Findings: []symbol.Finding{{
		Rule: symbol.RuleSingletonMutation, Severity: "ERROR", Remediation: "Avoid modifying injected dependencies at runtime.",
		Callee: &symbol.CallRef{Class: `\App\Dep`, Method: "setX"},
	}}}}

	aud.ResolveDependencyMutations(results)

	got := results[0].Findings[0]
	if got.Severity != "WARNING" || got.Remediation != "A subclass igor could not read may override App\\Dep::setX() and be the class injected here, so igor goes by the name of the method. If no override keeps anything in the object, add the finding to the baseline; if one changes the object, avoid the call at runtime or reset that state between requests." {
		t.Errorf("got %s %q", got.Severity, got.Remediation)
	}
}
