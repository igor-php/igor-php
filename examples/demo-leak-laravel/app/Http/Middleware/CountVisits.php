<?php

namespace App\Http\Middleware;

use Closure;
use Illuminate\Http\Request;
use Symfony\Component\HttpFoundation\Response;

// A route middleware: Laravel builds it for every request, but its static array lives as long as the worker
class CountVisits
{
    public static array $visits = [];

    public function handle(Request $request, Closure $next): Response
    {
        self::$visits[] = $request->path() . ' at ' . date('H:i:s');

        return $next($request);
    }
}
