<?php

namespace App\Service;

use Symfony\Component\Filesystem\Filesystem;
use Symfony\Component\HttpFoundation\BinaryFileResponse;
use Symfony\Component\HttpFoundation\File\File;
use Symfony\Component\HttpFoundation\Response;
use Symfony\Component\HttpFoundation\StreamedResponse;

/** A leaks*() method may leave its file behind, a cleans*() method deletes it, moves it or hands it over. */
class TempFilePaths
{
    public function __construct(private Filesystem $filesystem, private object $cache, private object $pdf)
    {
    }

    public function leaksWhenTheTryIsSkipped(bool $convert): void
    {
        $path = tempnam(sys_get_temp_dir(), 'a');
        if ($convert) {
            try {
                $this->pdf->render($path);
            } finally {
                unlink($path);
            }
        }
    }

    public function leaksWhenTheFinallyChecksSomethingElse(bool $keep): void
    {
        $path = tempnam(sys_get_temp_dir(), 'a');
        try {
            $this->pdf->render($path);
        } finally {
            if (!$keep) {
                unlink($path);
            }
        }
    }

    public function leaksOnOneOfTheReturns(bool $delete): Response
    {
        $path = tempnam(sys_get_temp_dir(), 'a');
        if ($delete) {
            return (new BinaryFileResponse($path))->deleteFileAfterSend(true);
        }

        return new BinaryFileResponse($path);
    }

    public function leaksWhenTheResponseIsReplaced(): Response
    {
        $path = tempnam(sys_get_temp_dir(), 'a');
        $response = (new BinaryFileResponse($path))->deleteFileAfterSend(true);
        $response = new Response('');

        return $response;
    }

    public function leaksTheFirstOfTwoFiles(): void
    {
        $path = tempnam(sys_get_temp_dir(), 'a');
        $path = tempnam(sys_get_temp_dir(), 'b');
        try {
            $this->pdf->render($path);
        } finally {
            unlink($path);
        }
    }

    public function leaksAllButTheLastOfALoop(array $pages): void
    {
        foreach ($pages as $page) {
            $path = tempnam(sys_get_temp_dir(), 'a');
            file_put_contents($path, $page);
        }
        unlink($path);
    }

    public function leaksWhenACacheEntryIsDeleted(): void
    {
        $path = tempnam(sys_get_temp_dir(), 'a');
        try {
            $this->pdf->render($path);
        } finally {
            $this->cache->delete($path);
        }
    }

    public function leaksWhenTheCallbackIsNotAResponse(): callable
    {
        $path = tempnam(sys_get_temp_dir(), 'a');

        return function () use ($path) {
            try {
                readfile($path);
            } finally {
                unlink($path);
            }
        };
    }

    public function leaksWhenACatchSwallowsTheFailure(): ?string
    {
        $path = tempnam(sys_get_temp_dir(), 'a');
        try {
            $this->pdf->render($path);
            unlink($path);
        } catch (\Exception) {
            return null;
        }

        return 'done';
    }

    public function leaksInASwitchCase(string $format): void
    {
        $path = tempnam(sys_get_temp_dir(), 'a');
        switch ($format) {
            case 'keep':
                break;
            default:
                unlink($path);
        }
    }

    public function leaksThroughTheFilesystemComponent(string $html): void
    {
        $this->filesystem->dumpFile(sys_get_temp_dir() . '/' . uniqid() . '.html', $html);
    }

    public function leaksTheSymfonyTempnam(): void
    {
        $path = $this->filesystem->tempnam(sys_get_temp_dir(), 'a');
        $this->pdf->render($path);
        $this->filesystem->remove($path);
    }

    public function leaksWhenTheListMissesTheFile(bool $keep): void
    {
        $paths = [];
        $path = tempnam(sys_get_temp_dir(), 'a');
        if ($keep) {
            $paths[] = $path;
        }
        array_map('unlink', $paths);
    }

    public function leaksWhenTheFinallyListMissesTheFile(bool $keep): void
    {
        $paths = [];
        try {
            $path = tempnam(sys_get_temp_dir(), 'a');
            if ($keep) {
                $paths[] = $path;
            }
        } finally {
            array_map('unlink', $paths);
        }
    }

    public function leaksWhenTheListIsEmptied(): void
    {
        $path = tempnam(sys_get_temp_dir(), 'a');
        $paths[] = $path;
        $paths = [];
        array_map('unlink', $paths);
    }

    public function leaksWhenItThrows(string $data): void
    {
        $path = tempnam(sys_get_temp_dir(), 'a');
        if (file_put_contents($path, $data) === false) {
            throw new \RuntimeException('disk full');
        }
        unlink($path);
    }

    public function leaksWhenACleanupLoopThrows(array $pages): void
    {
        $paths = [];
        foreach ($pages as $page) {
            $paths[] = tempnam(sys_get_temp_dir(), 'a');
        }
        foreach ($paths as $path) {
            $this->pdf->render($path);
            unlink($path);
        }
    }

    public function leaksTheFileWrittenAgain(string $data): void
    {
        $path = tempnam(sys_get_temp_dir(), 'a');
        unlink($path);
        file_put_contents($path, $data);
    }

    public function leaksWhenTheFailureComesBeforeTheTry(): void
    {
        $path = tempnam(sys_get_temp_dir(), 'a');
        $this->pdf->render($path);
        try {
            readfile($path);
        } finally {
            unlink($path);
        }
    }

    private function leaksAsTheCallerOnlyGetsAStatus(): bool
    {
        $path = tempnam(sys_get_temp_dir(), 'a');

        return $path !== false;
    }

    private function leaksOnOneSideOfTheReturn(bool $ok): ?string
    {
        $path = tempnam(sys_get_temp_dir(), 'a');

        return $ok ? $path : null;
    }

    private function cleansInItsCallerOrHasNoFile(): ?string
    {
        $path = tempnam(sys_get_temp_dir(), 'a');

        return $path !== false ? $path : null;
    }

    public function leaksTheFileRewrittenInTheCallback(): Response
    {
        $path = tempnam(sys_get_temp_dir(), 'a');

        return new StreamedResponse(function () use ($path) {
            unlink($path);
            file_put_contents($path, 'data');
        });
    }

    public function leaksTheFileRewrittenInTheFinally(): void
    {
        try {
            $path = tempnam(sys_get_temp_dir(), 'a');
            readfile($path);
        } finally {
            unlink($path);
            touch($path);
        }
    }

    public function leaksAnEmptyFile(): void
    {
        $path = sys_get_temp_dir() . '/' . uniqid();
        if (!file_put_contents($path, '')) {
            return;
        }
        unlink($path);
    }

    public function cleansWhenTheWriteFails(string $data): void
    {
        $path = sys_get_temp_dir() . '/' . uniqid();
        if (file_put_contents($path, $data) === false) {
            throw new \RuntimeException('disk full');
        }
        unlink($path);
    }

    private function cleansInItsCallerWithATernary(): ?string
    {
        return ($path = tempnam(sys_get_temp_dir(), 'a')) ? $path : null;
    }

    public function cleansAfterWritingAnotherFile(string $path): void
    {
        file_put_contents($path, 'data');
        $path = tempnam(sys_get_temp_dir(), 'a');
        unlink($path);
    }

    private function cleansInItsCallerAfterAGuard(string $dir): string
    {
        if (!is_dir($dir) || false === $path = tempnam($dir, 'a')) {
            throw new \RuntimeException('no temporary file');
        }

        return $path;
    }

    public function cleansWhenItThrowsAndCatches(string $data): void
    {
        $path = tempnam(sys_get_temp_dir(), 'a');
        try {
            if (file_put_contents($path, $data) === false) {
                throw new \RuntimeException('disk full');
            }
            unlink($path);
        } catch (\Exception $e) {
            unlink($path);

            throw $e;
        }
    }

    public function cleansOnceTheNameIsReused(string $target, string $data): void
    {
        $path = tempnam(sys_get_temp_dir(), 'a');
        unlink($path);
        $path = $target;
        file_put_contents($path, $data);
    }

    public function cleansOnFailureAndSuccess(): string
    {
        if (false === $path = tempnam(sys_get_temp_dir(), 'a')) {
            throw new \RuntimeException('no temporary file');
        }
        try {
            $text = $this->pdf->render($path);
            unlink($path);

            return $text;
        } catch (\Exception $e) {
            unlink($path);

            throw $e;
        }
    }

    public function cleansWithNothingThatThrowsInBetween(string $data): string
    {
        $path = tempnam(sys_get_temp_dir(), 'a');
        if ($path === false) {
            return '';
        }
        file_put_contents($path, $data);
        $type = mime_content_type($path);
        unlink($path);

        return $type;
    }

    public function cleansByWritingAtomically(string $target, string $data): void
    {
        $path = tempnam(dirname($target), 'a');
        file_put_contents($path, $data);
        rename($path, $target);
    }

    public function cleansByRenamingWithTheFilesystem(string $target): void
    {
        $path = $this->filesystem->tempnam(sys_get_temp_dir(), 'a');
        $this->pdf->render($path);
        $this->filesystem->rename($path, $target, true);
    }

    public function cleansEveryFileOfAList(array $pages): void
    {
        $paths = [];
        try {
            foreach ($pages as $page) {
                $paths[] = tempnam(sys_get_temp_dir(), 'a');
            }
            $this->pdf->merge($paths);
        } finally {
            foreach ($paths as $path) {
                if (is_file($path)) {
                    unlink($path);
                }
            }
        }
    }

    public function cleansAListThroughALocal(array $pages): void
    {
        $paths = [];
        try {
            foreach ($pages as $page) {
                $path = tempnam(sys_get_temp_dir(), 'a');
                $paths[] = $path;
                $this->pdf->render($path);
            }
        } finally {
            array_map('unlink', $paths);
        }
    }

    public function cleansInTheStreamedCallback(): Response
    {
        $path = tempnam(sys_get_temp_dir(), 'a');
        $response = new StreamedResponse(function () use ($path) {
            try {
                readfile($path);
            } finally {
                @unlink($path);
            }
        });
        $response->headers->set('Content-Type', 'application/pdf');

        return $response;
    }

    public function cleansNothingAsTheNameIsFixed(): void
    {
        touch(sys_get_temp_dir() . '/app.lock');
        $log = sprintf('%s/%s', sys_get_temp_dir(), self::class);
        file_put_contents($log, 'x');
    }

    public function cleansWithAShortCircuit(): void
    {
        $path = tempnam(sys_get_temp_dir(), 'a');
        try {
            $this->pdf->render($path);
        } finally {
            $path && file_exists($path) && unlink($path);
        }
    }

    private function cleansInItsCaller(): string
    {
        return tempnam(sys_get_temp_dir(), 'a');
    }

    protected function cleansInItsCallerAsAnObject(string $name): File
    {
        $path = sys_get_temp_dir() . '/' . $name;
        file_put_contents($path, '');

        return new File($path);
    }
}
