<?php

namespace App\ResetCalls;

use IgorPhp\IgorBundle\Attribute\WorkerSafe;
use Symfony\Contracts\Service\ResetInterface;

final class Order
{
    public string $status = 'new';
}

abstract class OrderManager
{
    private array $rows = [''];

    // Changes only the order it is given
    public function setStatus(Order $order, string $status): void
    {
        $order->status = $status;
    }

    #[WorkerSafe(reason: 'Holds one row')]
    public function setRow(string $status): void
    {
        $first = &$this->rows[0];
        $first = $status;
    }

    // The same without the attribute
    public function setUnvouched(string $status): void
    {
        $first = &$this->rows[0];
        $first = $status;
    }

    #[WorkerSafe(reason: 'Changes only the order it is given')]
    public function setVouched(Order $order, string $status): void
    {
        $order->status = $status;
    }
}

final class SalesOrderManager extends OrderManager
{
}

final class OrderHolder
{
    public function __construct(public readonly Order $order)
    {
    }
}

interface Unread
{
    public function setValue(string $value): void;
}

final class FixedFacade implements ResetInterface
{
    private ?Order $order = null;
    private Order $unsetOrder;

    public function __construct(
        private readonly OrderManager $clean,
        private readonly OrderManager $freshArgument,
        private readonly OrderManager $unsetArgument,
        private readonly OrderManager $keptArgument,
        private readonly OrderManager $keptVouched,
        private readonly OrderManager $vouched,
        private readonly OrderManager $unvouched,
        private readonly Unread $unread,
        #[WorkerSafe] private readonly Unread $vouchedProperty,
        private readonly Order $kept,
        private readonly OrderManager $nestedArgument,
        private readonly OrderHolder $holder,
    ) {
    }

    public function reset(): void
    {
        $this->order = null;
        unset($this->unsetOrder);
    }

    public function clean(Order $order): void
    {
        $this->clean->setStatus($order, 'a');
    }

    public function freshArgument(Order $order): void
    {
        $this->order = $order;
        $this->freshArgument->setStatus($this->order, 'a');
    }

    public function unsetArgument(Order $order): void
    {
        $this->unsetOrder = $order;
        $this->unsetArgument->setStatus($this->unsetOrder, 'a');
    }

    public function keptArgument(): void
    {
        $this->keptArgument->setStatus($this->kept, 'a');
    }

    public function nestedArgument(): void
    {
        $this->nestedArgument->setStatus($this->holder->order, 'a');
    }

    public function keptVouched(): void
    {
        $this->keptVouched->setVouched($this->kept, 'a');
    }

    public function vouched(): void
    {
        $this->vouched->setRow('a');
    }

    public function unvouched(): void
    {
        $this->unvouched->setUnvouched('a');
    }

    public function unread(): void
    {
        $this->unread->setValue('a');
    }

    public function vouchedProperty(): void
    {
        $this->vouchedProperty->setValue('a');
    }

    #[WorkerSafe]
    public function vouchedCaller(): void
    {
        $this->unread->setValue('a');
    }
}

final class ReplaceableFacade implements ResetInterface
{
    private OrderManager $clean;
    private Unread $unread;
    private ?Unread $replaced = null;

    public function reset(): void
    {
        $this->replaced = null;
    }

    public function clean(Order $order): void
    {
        $this->clean->setStatus($order, 'a');
    }

    public function first(): void
    {
        $this->unread->setValue('a');
    }

    public function second(): void
    {
        $this->unread->setValue('b');
    }

    public function replaced(): void
    {
        $this->replaced->setValue('a');
    }
}

final class ConditionalFacade implements ResetInterface
{
    private ?Order $order = null;
    private bool $enabled = false;

    public function __construct(private readonly OrderManager $manager)
    {
    }

    public function reset(): void
    {
        if ($this->enabled) {
            $this->order = null;
        }
    }

    public function handle(Order $order): void
    {
        $this->order = $order;
        $this->manager->setStatus($this->order, 'a');
    }
}

final class AssignedFacade implements ResetInterface
{
    private Unread $assigned;
    private OrderManager $manager;

    public function reset(): void
    {
    }

    public function replace(Unread $unread, OrderManager $manager): void
    {
        $this->assigned = $unread;
        $this->manager = $manager;
    }

    public function handle(Order $order): void
    {
        $this->assigned->setValue('a');
        $this->manager->setStatus($order, 'a');
    }
}

final class NestingFacade implements ResetInterface
{
    private Unread $outer;

    public function before(): void
    {
        $this->outer->setValue('a');
    }

    public function build(): object
    {
        return new class implements ResetInterface {
            private Unread $inner;

            public function reset(): void
            {
            }

            public function handle(): void
            {
                $this->inner->setValue('a');
            }
        };
    }

    public function reset(): void
    {
    }
}
