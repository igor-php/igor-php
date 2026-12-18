package analyzer

import (
	"reflect"
	"testing"
)

func harbor(body string) string {
	return `<?php
namespace App;
final class Harbor {
    private array $boats = [];
    private array $plan = [];
    private $berth;
    private static array $fleet = [];
    public function dock(Boat $visitor, array $options, string $label): void { ` + body + ` }
}`
}

// A destructuring that writes a property or an entry of an object writes it as a plain assignment
// does: through a local holding the object's own state, it is a change of the method.
func TestMethodState_DestructuringPropertyTargetOfSharedObject(t *testing.T) {
	cases := []struct {
		name, body string
		want       int
	}{
		{"a plain assignment, the model", `$boat = $this->boats[0]; $boat->moored = true;`, 1},
		{"two plain assignments, the model", `$boat = $this->boats[0]; $boat->moored = true; $boat->berth = 'A';`, 2},

		{"short form", `$boat = $this->boats[0]; [$boat->moored] = [true];`, 1},
		{"two targets", `$boat = $this->boats[0]; [$boat->moored, $boat->berth] = [true, 'A'];`, 2},
		{"list()", `$boat = $this->boats[0]; list($boat->moored) = [true];`, 1},
		{"keyed", `$boat = $this->boats[0]; ['moored' => $boat->moored] = $this->plan;`, 1},
		{"nested", `$boat = $this->boats[0]; [[$boat->moored]] = [[true]];`, 1},
		{"an entry of the object", `$boat = $this->boats[0]; [$boat->crew[0]] = ['Ana'];`, 1},
		{"a local a destructuring filled", `[$boat] = $this->boats; [$boat->moored] = [true];`, 1},
		{"the variable of a foreach", `foreach ($this->boats as $boat) { [$boat->moored] = [true]; }`, 1},
		{"a static property", `$boat = self::$fleet[0]; [$boat->moored] = [true];`, 1},
		{"a local holding $this", `$me = $this; [$me->berth] = ['A'];`, 1},
		{"beside a property of the object, a local then written", `[$this->berth, $boat] = ['A', $this->boats[0]]; $boat->moored = true;`, 2},
		{"the target of a foreach, the model", `$boat = $this->boats[0]; foreach ($options as $boat->moored) {}`, 1},
		{"the target of a foreach", `$boat = $this->boats[0]; foreach ($options as [$boat->moored]) {}`, 1},
		{"bound by reference, then a property written, the model", `$boat = $this->boats[0]; $boat->moored = &$options[0]; $boat->berth = $options[1];`, 1},
		{"bound by reference beside a property written", `$boat = $this->boats[0]; [&$boat->moored, $boat->berth] = $options;`, 1},

		{"an object the method built", `$fresh = new Boat(); [$fresh->moored] = [true];`, 0},
		{"an entry of an array parameter passed by value", `[$options['moored']] = [true];`, 0},
		{"an entry of an array the method built", `$entries = []; [$entries['first']] = [true];`, 0},
		{"a parameter", `[$visitor->moored] = [true];`, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code := harbor(c.body)

			engine := walkForState(code)
			got := len(engine.states["dock"].Changes)

			if got != c.want {
				t.Errorf("got %d changes, want %d", got, c.want)
			}
		})
	}
}

// Rooted at a parameter, or at a local holding one, a property or an entry a destructuring writes
// is a change to that parameter, as with a plain assignment.
func TestMethodState_DestructuringPropertyTargetOfParameter(t *testing.T) {
	cases := []struct {
		name, body string
		want       []int
	}{
		{"a plain assignment, the model", `$visitor->moored = true;`, []int{0}},
		{"an object stored in an array the method built, the model", `$entries = []; $entries['first'] = $visitor; $entries['first']->moored = true;`, []int{0}},

		{"short form", `[$visitor->moored] = [true];`, []int{0}},
		{"list()", `list($visitor->moored, $visitor->berth) = [true, 'A'];`, []int{0}},
		{"keyed", `['berth' => $visitor->berth] = $options;`, []int{0}},
		{"nested", `[[$visitor->moored]] = [[true]];`, []int{0}},
		{"the result of a function", `[$visitor->name, $visitor->berth] = explode(' ', $label, 2);`, []int{0}},
		{"an entry of the object", `[$visitor->crew[0]] = ['Ana'];`, []int{0}},
		{"a local holding the parameter", `$guest = $visitor; [$guest->moored] = [true];`, []int{0}},
		{"beside a property of the object", `[$this->berth, $visitor->berth] = ['A', 'B'];`, []int{0}},
		{"an element left without a value", `[$moored, $visitor->berth] = [true];`, []int{0}},
		{"an object stored in an array the method built", `$entries = []; [$entries['first']] = [$visitor]; $entries['first']->moored = true;`, []int{0}},
		{"a nested destructuring left without a value", `[$moored, [$visitor->berth]] = [true];`, []int{0}},
		{"an object stored in a loop in an array the method built, the model", `$entries = []; foreach ([1] as $i) { $entries['first'] = $visitor; } $entries['first']->moored = true;`, []int{0}},
		{"an object stored in a loop in an array the method built", `$entries = []; foreach ([1] as $i) { [$entries['first']] = [$visitor]; } $entries['first']->moored = true;`, []int{0}},

		{"an object the method built", `$fresh = new Boat(); [$fresh->moored] = [true];`, nil},
		{"an entry of an array parameter passed by value", `[$options['moored']] = [true];`, nil},
		{"an array the method built around the parameter, the model", `$entries = [$visitor]; $entries['first'] = new Boat(); $entries['second'] = true;`, nil},
		{"an array the method built around the parameter", `$entries = [$visitor]; [$entries['first']] = [new Boat()]; $entries['second'] = true;`, nil},
		{"an array the method built around the parameter, keyed", `$entries = [$visitor]; ['a' => $entries['first']] = ['a' => new Boat()]; $entries['second'] = true;`, nil},
		{"an array the method built around the parameter, in a loop, the model", `$parts = [$visitor]; foreach ([1, 2] as $i) { $parts[$i] = new Boat(); }`, nil},
		{"an array the method built around the parameter, in a loop", `$parts = [$visitor]; foreach ([1, 2] as $i) { [$parts[$i]] = [new Boat()]; }`, nil},
		{"an object a property holds", `[$boat] = $this->boats; [$boat->moored] = [true];`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code := harbor(c.body)

			engine := walkForState(code)
			got := engine.states["dock"].MutatedParams

			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("changed parameters = %v, want %v", got, c.want)
			}
		})
	}
}
