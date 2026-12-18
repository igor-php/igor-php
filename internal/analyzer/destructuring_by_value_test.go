package analyzer

import (
	"reflect"
	"testing"
)

func greenhouse(body string) string {
	return `<?php
namespace App;
final class Greenhouse {
    private array $planters = [];
    private array $labels = [];
    private $lead;
    private static array $nursery = [];
    public function tend(array $given): void { ` + body + ` }
}`
}

// A destructuring by value copies the handle of an object, not the object: the local it fills is
// followed like the one a plain assignment or a foreach fills from the same value.
func TestMethodState_DestructuringByValueFollowsItsLocals(t *testing.T) {
	cases := []struct {
		name, body string
		want       int
	}{
		{"a plain assignment, the model", `$planter = $this->planters[0]; $planter->watered = true;`, 1},
		{"a foreach, the model", `foreach ($this->planters as $planter) { $planter->watered = true; }`, 1},

		{"short form", `[$planter] = $this->planters; $planter->watered = true;`, 1},
		{"a setter called", `[$planter] = $this->planters; $planter->setWatered(true);`, 1},
		{"list()", `list($planter) = $this->planters; $planter->watered = true;`, 1},
		{"after a skipped element", `[, $planter] = $this->planters; $planter->watered = true;`, 1},
		{"keyed", `['fern' => $planter] = $this->planters; $planter->watered = true;`, 1},
		{"nested", `[[$planter]] = $this->planters; $planter->watered = true;`, 1},
		{"keyed and nested", `['bench' => ['left' => $planter]] = $this->planters; $planter->watered = true;`, 1},
		{"an entry of the property", `[$planter] = $this->planters['bench']; $planter->watered = true;`, 1},
		{"in a loop", `foreach ($given as $turn) { [$planter] = $this->planters; $planter->watered = true; }`, 1},

		{"static property, short form", `[$planter] = self::$nursery; $planter->watered = true;`, 1},
		{"static property, list()", `list($planter) = static::$nursery; $planter->watered = true;`, 1},
		{"static property, keyed", `['fern' => $planter] = self::$nursery; $planter->watered = true;`, 1},
		{"static property, nested", `[[$planter]] = self::$nursery; $planter->watered = true;`, 1},

		{"a local holding the property", `$all = $this->planters; [$planter] = $all; $planter->watered = true;`, 1},
		{"a local holding the property, swapped into another", `$spare = new Planter(); $planter = $this->lead; [$planter, $spare] = [$spare, $planter]; $spare->watered = true;`, 1},
		{"an array literal", `[$planter, $label] = [$this->lead, 'fern']; $planter->watered = true;`, 1},
		{"an array literal, nested", `[[$planter], $spare] = [[$this->lead], new Planter()]; $planter->watered = true;`, 1},
		{"an array literal, keyed", `['lead' => $planter] = ['lead' => $this->lead]; $planter->watered = true;`, 1},
		{"a local that held one property, then filled from another", `$planter = $this->lead; [$planter] = $this->planters; $planter->setWatered(true);`, 1},

		// Igor cannot tell an array, which is copied, from an ArrayAccess object, which is not
		{"an entry written through a plain assignment, the model", `$row = $this->labels[0]; $row[] = 'basil';`, 1},
		{"an entry written", `[$row] = $this->labels; $row[] = 'basil';`, 1},

		// Giving the local another value changes nothing, and neither does an object of the method
		{"the local reassigned", `[$label] = $this->labels; $label = 'basil';`, 0},
		{"the local reassigned, nested", `[[$label]] = $this->labels; $label = 'basil';`, 0},
		{"only read", `[$planter] = $this->planters; $planter->isWatered();`, 0},
		{"taken out of an array the method built", `$spares = [new Planter()]; [$spare] = $spares; $spare->watered = true;`, 0},
		{"taken out of what a factory builds", `[$planter] = $this->lead->createPair(); $planter->watered = true;`, 0},
		{"the key of a keyed form is only read", `$slot = 'bench'; [$slot => $planter] = $this->planters; $slot[0] = 'B';`, 0},

		// Given an array literal, each local holds its own element
		{"the element beside the property", `[$planter, $spare] = [$this->lead, new Planter()]; $spare->watered = true;`, 0},
		{"the element beside the property, nested", `[[$planter], $spare] = [[$this->lead], new Planter()]; $spare->watered = true;`, 0},
		{"$this, the model", `$me = $this; $me->setLabel('fern');`, 0},
		{"$this in an array literal", `[$me] = [$this]; $me->setLabel('fern');`, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code := greenhouse(c.body)

			engine := walkForState(code)
			got := len(engine.states["tend"].Changes)

			if got != c.want {
				t.Errorf("got %d changes, want %d", got, c.want)
			}
		})
	}
}

// Filled from a parameter, the local holds the objects the caller passed: changing one is a
// change to that parameter, as in a foreach over it.
func TestMethodState_DestructuringByValueLinksItsLocalsToTheParameter(t *testing.T) {
	cases := []struct {
		name, body string
		want       []int
	}{
		{"a foreach, the model", `foreach ($given as $planter) { $planter->watered = true; }`, []int{0}},

		{"short form", `[$planter] = $given; $planter->watered = true;`, []int{0}},
		{"a setter called", `[$planter] = $given; $planter->setWatered(true);`, []int{0}},
		{"list()", `list(, $planter) = $given; $planter->watered = true;`, []int{0}},
		{"keyed", `['fern' => $planter] = $given; $planter->watered = true;`, []int{0}},
		{"nested", `[[$planter]] = $given; $planter->watered = true;`, []int{0}},

		{"an array literal", `[$kept, $spare] = [$given, new Planter()]; $kept->watered = true;`, []int{0}},

		{"the local reassigned", `[$label] = $given; $label = 'basil';`, nil},
		{"the element beside the parameter", `[$kept, $spare] = [$given, new Planter()]; $spare->watered = true;`, nil},
		{"filled from a property", `[$planter] = $this->planters; $planter->watered = true;`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code := greenhouse(c.body)

			engine := walkForState(code)
			got := engine.states["tend"].MutatedParams

			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("changed parameters = %v, want %v", got, c.want)
			}
		})
	}
}
