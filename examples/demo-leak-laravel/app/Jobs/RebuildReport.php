<?php

namespace App\Jobs;

use Illuminate\Contracts\Queue\ShouldQueue;

// A queued job: `php artisan queue:work` runs it in a long-running worker, where its static cache
// grows with every job. The lab runs no queue worker: only Igor shows this one.
class RebuildReport implements ShouldQueue
{
    private static array $built = [];

    public function __construct(private string $month)
    {
    }

    public function handle(): void
    {
        self::$built[$this->month] = 'report for ' . $this->month;
    }
}
