<?php

declare(strict_types=1);

namespace App\StaticFactory;

use Closure;
use IgorPhp\IgorBundle\Attribute\WorkerSafe;

final readonly class Rows
{
    /**
     * @param list<array{id: int}> $rows
     */
    public function __construct(
        private array $rows,
        private Closure|null $mapPage = null,
    ) {
    }

    /**
     * @param list<array{id: int}> $rows
     */
    public static function fromList(array $rows): self
    {
        return new self($rows);
    }

    #[WorkerSafe(reason: 'Returns a new instance holding the closure for this call only')]
    public function mapPage(Closure $mapPage): self
    {
        return new self($this->rows, $mapPage);
    }

    /**
     * @return list<array<string, mixed>>
     */
    public function fetch(): array
    {
        return $this->mapPage === null ? $this->rows : ($this->mapPage)($this->rows);
    }
}

final class ReportController
{
    private $untypedRows;

    /**
     * @return list<array<string, mixed>>
     */
    public function fromStaticFactory(string $prefix): array
    {
        $rows = Rows::fromList($this->loadRows());

        return $rows->mapPage(function (array $rows) use ($prefix): array {
            return array_map(function (array $row) use ($prefix): array {
                return [...$row, 'label' => $prefix.$row['id']];
            }, $rows);
        })->fetch();
    }

    /**
     * @return list<array<string, mixed>>
     */
    public function fromNew(string $prefix): array
    {
        $rows = new Rows($this->loadRows());

        return $rows->mapPage(function (array $rows) use ($prefix): array {
            return array_map(static fn (array $row): array => [...$row, 'label' => $prefix.$row['id']], $rows);
        })->fetch();
    }

    /**
     * @return list<array<string, mixed>>
     */
    public function fromMethodReturnType(string $prefix): array
    {
        $rows = $this->createRows();

        return $rows->mapPage(function (array $rows) use ($prefix): array {
            return array_map(static fn (array $row): array => [...$row, 'label' => $prefix.$row['id']], $rows);
        })->fetch();
    }

    private function createRows(): Rows
    {
        return Rows::fromList($this->loadRows());
    }

    // The type of self:: is this class
    public function fromSelf(string $prefix): array
    {
        $rows = self::wrap($this->loadRows());

        return $rows->mapPage(function (array $rows) use ($prefix): array {
            return [$prefix];
        })->fetch();
    }

    // Reported: keepPage() stores the closure in the object
    public function kept(string $prefix): void
    {
        $rows = Registry::fromList($this->loadRows());
        $rows->keepPage(function (array $rows) use ($prefix): array {
            return [$prefix];
        });
    }

    // Reported: the second call returns no type, so what $rows held before says nothing
    public function reassigned(string $prefix): void
    {
        $rows = Rows::fromList($this->loadRows());
        $rows = Untyped::fromList($this->loadRows());
        $rows->mapPage(function (array $rows) use ($prefix): array {
            return [$prefix];
        });
    }

    // Reported: another $rows, in a closure, does not replace the one of the method
    public function keptPastClosure(string $prefix): void
    {
        $rows = Registry::fromList($this->loadRows());
        $unused = function (): void {
            $rows = null;
        };
        $rows->keepPage(function (array $rows) use ($prefix): array {
            return [$prefix];
        });
    }

    // Reported: the closure replaces $rows, which it takes by reference
    public function replacedByReference(string $prefix): void
    {
        $rows = Rows::fromList($this->loadRows());
        (function () use (&$rows): void {
            $rows = $this->untypedRows;
        })();
        $rows->mapPage(function (array $rows) use ($prefix): array {
            return [$prefix];
        });
    }

    // Reported: keepPage() runs on the object $rows held before the assignment
    public function keptInAssignment(string $prefix): void
    {
        $rows = Registry::fromList($this->loadRows());
        $rows = $this->wrapUntyped($rows->keepPage(function (array $rows) use ($prefix): array {
            return [$prefix];
        }));
    }

    private function wrapUntyped($value)
    {
        return $value;
    }

    // Reported: the property declares no type either
    public function replacedByProperty(string $prefix): void
    {
        $rows = Rows::fromList($this->loadRows());
        $rows = $this->untypedRows;
        $rows->mapPage(function (array $rows) use ($prefix): array {
            return [$prefix];
        });
    }

    // Reported: nor does the method
    public function replacedByCall(string $prefix): void
    {
        $rows = Rows::fromList($this->loadRows());
        $rows = $this->untypedRows();
        $rows->mapPage(function (array $rows) use ($prefix): array {
            return [$prefix];
        });
    }

    private function untypedRows()
    {
        return $this->untypedRows;
    }

    // Reported: the class is only known at runtime
    public function dynamic(string $class, string $prefix): void
    {
        $rows = $class::fromList($this->loadRows());
        $rows->mapPage(function (array $rows) use ($prefix): array {
            return [$prefix];
        });
    }

    private static function wrap(array $rows): Rows
    {
        return new Rows($rows);
    }

    /**
     * @return list<array{id: int}>
     */
    private function loadRows(): array
    {
        return [['id' => 1], ['id' => 2]];
    }
}

final class Registry
{
    private array $pages = [];

    public static function fromList(array $rows): static
    {
        return new static();
    }

    public function keepPage(Closure $page): void
    {
        $this->pages[] = $page;
    }
}

final class Untyped
{
    public static function fromList(array $rows)
    {
        return $rows[0];
    }
}
