<?php

namespace App;

use Symfony\Component\Form\FormInterface;
use Symfony\Component\HttpFoundation\Request;
use Symfony\UX\TwigComponent\MountedComponent;
use Twig\Node\Node;

final class DocumentedKeys
{
    /** @var \WeakMap<MountedComponent, true> the components whose controller is called */
    private \WeakMap $called;

    /**
     * @var \WeakMap<FormInterface, array<string, true>>
     */
    private \WeakMap $claimed;

    /** @var \WeakMap<Node, array<string, mixed>> */
    private \WeakMap $constants;

    /** @var \WeakMap<Request|EntityManager, true> */
    private \WeakMap $either;

    /** @var \WeakMap<object, true> */
    private \WeakMap $objects;

    /** @var \WeakMap<EntityManager, true> */
    private \WeakMap $managers;

    private \WeakMap $undocumented;

    public function onController(Request $request): void
    {
        $mounted = $request->attributes->get('_mounted_component');
        unset($this->called[$mounted]);
        $this->called[$mounted] = true;
        $this->either[$mounted] = true; // reported
        $this->objects[$mounted] = true; // reported
        $this->managers[$mounted] = true; // reported
        $this->undocumented[$mounted] = true; // reported
        $this->called[$mounted] = $mounted; // reported
    }

    public function claim(?FormInterface $root, string $id): void
    {
        $claimed = $this->claimed[$root] ?? [];
        $claimed[$id] = true;
        $this->claimed[$root] = $claimed;
    }

    public function enter(Node $node, EntityManager $em): void
    {
        $this->constants[$node] = ['a' => 1];
        $this->constants[$em] = ['a' => 1]; // reported
    }
}
