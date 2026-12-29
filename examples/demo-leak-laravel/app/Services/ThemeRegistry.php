<?php

namespace App\Services;

// Warmed by Octane, and only reached through the App\Facades\Theme facade or app()
class ThemeRegistry
{
    private array $variables = [];

    public function share(string $name, string $value): void
    {
        $this->variables[$name] = $value;
    }

    public function all(): array
    {
        return $this->variables;
    }
}
