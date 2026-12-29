<?php

namespace App\Service;

use App\Attribute\WorkerSafe;
use Symfony\Component\Filesystem\Filesystem;
use Symfony\Component\HttpFoundation\BinaryFileResponse;
use Symfony\Component\HttpFoundation\File\File;
use Symfony\Component\HttpFoundation\ResponseHeaderBag;

class TempFileLeakService
{
    public function __construct(private readonly Filesystem $filesystem)
    {
        // Boot-time initialization in __construct is safe
        $bootPath = tempnam(sys_get_temp_dir(), 'boot_');
        @unlink($bootPath);
    }

    // ❌ Reported once: sys_get_temp_dir() + sprintf + file_put_contents returning new File($path)
    public function exportAsFile(string $id, string $csv): File
    {
        $path = sprintf('%s/export_%s.csv', sys_get_temp_dir(), $id);
        file_put_contents($path, $csv);

        return new File($path);
    }

    // ❌ Reported once (on $path = tempnam(...), not again on file_put_contents)
    public function tempnamWithoutCleanup(string $data): string
    {
        $path = tempnam(sys_get_temp_dir(), 'report_');
        file_put_contents($path, $data);

        return $path;
    }

    // ❌ Reported: BinaryFileResponse without deleteFileAfterSend(true)
    public function downloadWithoutDelete(string $data): BinaryFileResponse
    {
        $path = tempnam(sys_get_temp_dir(), 'dl_');
        file_put_contents($path, $data);

        return new BinaryFileResponse($path);
    }

    // ❌ Reported: BinaryFileResponse with deleteFileAfterSend(false)
    public function downloadWithDeleteFalse(string $data): BinaryFileResponse
    {
        $path = tempnam(sys_get_temp_dir(), 'dl_');
        file_put_contents($path, $data);

        return (new BinaryFileResponse($path))->deleteFileAfterSend(false);
    }

    // ✅ Safe: cleaned up in finally via @unlink($path)
    public function processWithFinallyUnlink(string $payload): string
    {
        $path = tempnam(sys_get_temp_dir(), 'proc_');
        try {
            file_put_contents($path, $payload);
            return sha1_file($path) ?: '';
        } finally {
            if ($path && file_exists($path)) {
                @unlink($path);
            }
        }
    }

    // ✅ Safe: cleaned up in finally via Filesystem::remove()
    public function processWithFilesystemRemove(string $payload): string
    {
        $dir = sys_get_temp_dir();
        $path = $dir . '/worker_tmp_' . uniqid('', true);
        try {
            file_put_contents($path, $payload);
            return md5_file($path) ?: '';
        } finally {
            $this->filesystem->remove($path);
        }
    }

    // ✅ Safe: BinaryFileResponse::deleteFileAfterSend(true)
    public function downloadWithDeleteAfterSend(string $data): BinaryFileResponse
    {
        $path = tempnam(sys_get_temp_dir(), 'dl_');
        file_put_contents($path, $data);

        return (new BinaryFileResponse($path))
            ->setContentDisposition(ResponseHeaderBag::DISPOSITION_ATTACHMENT, 'report.csv')
            ->deleteFileAfterSend(true);
    }

    // ✅ Safe: purely reading from sys_get_temp_dir()
    public function readOnlyFromTempDir(string $name): ?string
    {
        $path = sys_get_temp_dir() . '/' . basename($name);
        if (!is_file($path) || !file_exists($path)) {
            return null;
        }
        $handle = fopen($path, 'rb');
        if ($handle !== false) {
            fclose($handle);
        }

        return file_get_contents($path) ?: null;
    }

    #[WorkerSafe]
    public function workerSafeTempFile(): string
    {
        return tempnam(sys_get_temp_dir(), 'safe_') ?: '';
    }

    public function ignoredTempFile(): string
    {
        // @igor-ignore
        $path = tempnam(sys_get_temp_dir(), 'ignored_');

        return $path ?: '';
    }
}
