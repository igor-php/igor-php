<?php

namespace App\Facades;

use App\Services\ThemeRegistry;
use Illuminate\Support\Facades\Facade;

class Theme extends Facade
{
    protected static function getFacadeAccessor(): string
    {
        return ThemeRegistry::class;
    }
}
