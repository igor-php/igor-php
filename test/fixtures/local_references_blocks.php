<?php

namespace {
    // In the block of the global namespace, an unqualified count() can only be the function of PHP
    class PlainSketcher
    {
        public function addPlainBlockStages(array $stages): array
        {
            $trail = [];
            $leg = &$trail;
            $leg[] = count($stages);

            return $trail;
        }
    }

    class PlainController
    {
        public function __construct(private PlainSketcher $sketcher)
        {
        }

        public function plainBlockStages(): array
        {
            return $this->sketcher->addPlainBlockStages(['north', 'south']);
        }
    }
}

namespace App\Trails\Blocks {
    use function count;

    // count() is the function of PHP in this block, which imports it
    class ImportingSketcher
    {
        public function addBlockImported(array $stages): array
        {
            $trail = [];
            $leg = &$trail;
            $leg[] = count($stages);

            return $trail;
        }
    }

    class ImportingController
    {
        public function __construct(private ImportingSketcher $sketcher)
        {
        }

        public function blockImported(): array
        {
            return $this->sketcher->addBlockImported(['north', 'south']);
        }
    }

    // The log of the trail being walked: shared state
    class BlockLog
    {
        private static ?\ArrayObject $log = null;

        public static function log(): \ArrayObject
        {
            return self::$log ??= new \ArrayObject();
        }
    }

    // Not the sizeof() of PHP: it hands out the shared log
    function sizeof(array $stages): \ArrayObject
    {
        return BlockLog::log();
    }
}

namespace App\Trails\Blocks {
    // In a namespace, an unqualified sizeof() or trim() is the function of the namespace when
    // there is one: another block declares the first, the method itself declares the second.
    class BlockSketcher
    {
        public function addSized(array $stages): void
        {
            $pile = sizeof($stages);
            $top = &$pile;
            $top[] = 'summit';
        }

        public function addTrimmed(): void
        {
            if (!\function_exists('App\Trails\Blocks\trim')) {
                function trim(string $name): \ArrayObject
                {
                    return BlockLog::log();
                }
            }
            $pile = trim('north');
            $top = &$pile;
            $top[] = 'summit';
        }

        // The import of the block above does not apply to this one
        public function addBlockCounted(array $stages): void
        {
            $pile = count($stages);
            $top = &$pile;
            $top[] = 'summit';
        }
    }

    class BlockController
    {
        public function __construct(private BlockSketcher $sketcher)
        {
        }

        public function sized(): void
        {
            $this->sketcher->addSized(['north', 'south']);
        }

        public function trimmed(): void
        {
            $this->sketcher->addTrimmed();
        }

        public function blockCounted(): void
        {
            $this->sketcher->addBlockCounted(['north', 'south']);
        }
    }
}
