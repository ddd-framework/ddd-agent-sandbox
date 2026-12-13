<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes;

use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerDirectoryListing;
use DDD\Domain\AI\Entities\Sandboxes\RunnerAdministration\SandboxRunnerDirectoryEntry;
use DDD\Domain\AI\Entities\Sandboxes\SandboxRunnerHandle;
use DDD\Domain\AI\Exceptions\Sandboxes\SandboxRunnerException;
use DDD\Domain\AI\Services\Sandboxes\SandboxRunnerClientService;
use DDD\Infrastructure\Exceptions\InternalErrorException;

/**
 * A runner pool in memory: one session per address, files per session, `true`, `mkdir -p` and `rm -f --` as commands;
 * every other command exits 0 and may be given a scripted effect.
 */
class FakeSandboxRunnerClientService extends SandboxRunnerClientService
{
    /** @var string[] */
    public array $runnerAddresses = ['10.0.0.1:8080'];

    /** @var bool Whether the sandbox counts as enabled */
    public bool $isSandboxEnabledForTest = true;

    /** @var array<string, array<string, string>> files (path => bytes) by session id */
    public array $filesBySessionId = [];

    /** @var string[] session id by runner address */
    public array $sessionIdsByAddress = [];

    /** @var array<string, array<string, string>> the environment of each claimed session */
    public array $environmentsBySessionId = [];

    /** @var string[] every command run, in order */
    public array $executedCommands = [];

    /** @var int */
    public int $claimCount = 0;

    /** @var array<string, string> the blobs the drive cache holds (bytes by sha256) */
    public array $driveBlobsBySha256 = [];

    /** @var string[] the paths read with a time limit (the texts of changed files), in order */
    public array $filePathsReadWithin = [];

    /** @var string[] the sha256 of every drive blob read, in order */
    public array $driveBlobsRead = [];

    /** @var string[] session ids whose save fails (their manifest read throws a non-runner error) */
    public array $failingSaveSessionIds = [];

    /** @var string[] cwd of every executed command, in order */
    public array $executedCwds = [];

    public function resolveRunnerAddresses(?string $poolName = null): array
    {
        return $this->runnerAddresses;
    }

    public function claimSession(string $runnerAddress, string $workspaceKey, array $environment, array $inlineFiles): array
    {
        if (isset($this->sessionIdsByAddress[$runnerAddress])) {
            throw SandboxRunnerException::fromRunner(503, SandboxRunnerException::RUNNER_BUSY, 'busy');
        }
        $this->claimCount++;
        $sessionId = 's' . $this->claimCount;
        $this->sessionIdsByAddress[$runnerAddress] = $sessionId;
        $this->environmentsBySessionId[$sessionId] = $environment;
        $this->filesBySessionId[$sessionId] = [];
        foreach ($inlineFiles as $inlineFile) {
            $this->filesBySessionId[$sessionId][$inlineFile['path']] = base64_decode($inlineFile['contentBase64']);
        }
        return ['sessionId' => $sessionId, 'uid' => 10001, 'workspace' => '/workspace', 'restoredFiles' => count($inlineFiles)];
    }

    /** @var array<string, int> per shell name, how many more commands it answers SHELL_BUSY (a parallel call holds it) */
    public array $busyAnswersLeftByShellName = [];

    /** @var string[] the shells of the commands executed, in order */
    public array $executedShellNames = [];

    /** @var string[] the folders listed, in order */
    public array $listedFolderPaths = [];

    /** @var string[] folders whose listing is cut (more entries than the runner lists): it names none of their files */
    public array $truncatedListingFolderPaths = [];

    /** Whether the runner refuses listings (a runner without the route) */
    public bool $refusesListings = false;

    /** @var string[] the files read whole, in order */
    public array $filePathsRead = [];

    public function execute(SandboxRunnerHandle $runnerHandle, string $command, string $shellName, ?string $cwd, int $timeoutSeconds, bool $background, ?callable $outputListener = null): array
    {
        [$runnerAddress, $sessionId] = $this->requireSession($runnerHandle);
        $this->executedShellNames[] = $shellName;
        if (($this->busyAnswersLeftByShellName[$shellName] ?? 0) > 0) {
            $this->busyAnswersLeftByShellName[$shellName]--;
            throw SandboxRunnerException::fromRunner(409, SandboxRunnerException::SHELL_BUSY, 'the shell is running another command');
        }
        $this->executedCommands[] = $command;
        $this->executedCwds[] = (string)$cwd;
        if (preg_match('/\bexit (\d+)$/', $command, $matches) === 1) {
            // like the runner: the command ended its shell, so no status reports where it ran; the dead shell's start
            // directory is answered as cwd
            return ['status' => 'OK', 'exitCode' => (int)$matches[1], 'durationMs' => 5, 'cwd' => '/workspace', 'shellExited' => true, 'stdout' => ['head' => '', 'tail' => ''], 'stderr' => ['head' => '', 'tail' => '']];
        }
        if (preg_match("/^stat -L -c %s -- '([^']+)' && test -f /", $command, $matches) === 1) {
            $statedBytes = $this->filesBySessionId[$sessionId][$matches[1]] ?? null;
            return ['status' => 'OK', 'exitCode' => $statedBytes === null ? 1 : 0, 'durationMs' => 5, 'cwd' => $cwd ?? '/workspace', 'stdout' => ['head' => $statedBytes === null ? '' : strlen($statedBytes) . "\n", 'tail' => ''], 'stderr' => ['head' => '', 'tail' => '']];
        }
        if (str_starts_with($command, 'rm -f -- ')) {
            foreach (str_getcsv(substr($command, strlen('rm -f -- ')), ' ', "'") as $removedPath) {
                unset($this->filesBySessionId[$sessionId][$removedPath]);
            }
        }
        if (preg_match('/^echo (\S+) > (\S+)$/', $command, $matches) === 1) {
            $this->filesBySessionId[$sessionId][$matches[2]] = $matches[1] . "\n";
        }
        return ['status' => 'OK', 'exitCode' => 0, 'durationMs' => 5, 'cwd' => $cwd ?? '/workspace', 'stdout' => ['head' => '', 'tail' => ''], 'stderr' => ['head' => '', 'tail' => '']];
    }

    /** One folder of the session's files, like the runner's listing (files only; a missing folder: FILE_NOT_FOUND). */
    public function listDirectory(SandboxRunnerHandle $runnerHandle, string $relativePath): SandboxRunnerDirectoryListing
    {
        [$runnerAddress, $sessionId] = $this->requireSession($runnerHandle);
        $this->listedFolderPaths[] = $relativePath;
        if ($this->refusesListings) {
            throw SandboxRunnerException::fromRunner(404, 'NOT_FOUND', 'no such route');
        }
        $directoryListing = new SandboxRunnerDirectoryListing();
        $directoryListing->path = $relativePath;
        if (in_array($relativePath, $this->truncatedListingFolderPaths, true)) {
            $directoryListing->isTruncated = true;
            return $directoryListing;
        }
        $folderPrefix = $relativePath === '' ? '' : rtrim($relativePath, '/') . '/';
        foreach ($this->filesBySessionId[$sessionId] ?? [] as $filePath => $fileBytes) {
            $filePath = (string)$filePath;
            if ($folderPrefix !== '' && !str_starts_with($filePath, $folderPrefix)) {
                continue;
            }
            $restPath = substr($filePath, strlen($folderPrefix));
            if ($restPath === '' || str_contains($restPath, '/')) {
                continue;
            }
            $directoryEntry = new SandboxRunnerDirectoryEntry();
            $directoryEntry->name = $restPath;
            $directoryEntry->size = strlen($fileBytes);
            $directoryListing->entries[] = $directoryEntry;
        }
        if ($directoryListing->entries === [] && $relativePath !== '') {
            throw SandboxRunnerException::fromRunner(404, SandboxRunnerException::FILE_NOT_FOUND, 'no such directory');
        }
        return $directoryListing;
    }

    public function readFileBytes(SandboxRunnerHandle $runnerHandle, string $relativePath): string
    {
        [$runnerAddress, $sessionId] = $this->requireSession($runnerHandle);
        $this->filePathsRead[] = $relativePath;
        if (!isset($this->filesBySessionId[$sessionId][$relativePath])) {
            throw SandboxRunnerException::fromRunner(404, SandboxRunnerException::FILE_NOT_FOUND, 'no such file');
        }
        return $this->filesBySessionId[$sessionId][$relativePath];
    }

    public function readFileBytesWithin(SandboxRunnerHandle $runnerHandle, string $relativePath, int $timeoutSeconds): string
    {
        $this->filePathsReadWithin[] = $relativePath;
        return $this->readFileBytes($runnerHandle, $relativePath);
    }

    public function readDriveBlobBytes(SandboxRunnerHandle $runnerHandle, string $sha256, int $timeoutSeconds = self::DEFAULT_CALL_TIMEOUT_SECONDS): string
    {
        [$runnerAddress, $sessionId] = $this->requireSession($runnerHandle);
        $this->driveBlobsRead[] = $sha256;
        if (!isset($this->driveBlobsBySha256[$sha256])) {
            throw SandboxRunnerException::fromRunner(404, SandboxRunnerException::BLOB_NOT_FOUND, 'no such blob in the cache (stage first)');
        }
        return $this->driveBlobsBySha256[$sha256];
    }

    public function writeFileBytes(SandboxRunnerHandle $runnerHandle, string $relativePath, string $bytes, ?string $mode = null, ?string $mtime = null): array
    {
        [$runnerAddress, $sessionId] = $this->requireSession($runnerHandle);
        $this->filesBySessionId[$sessionId][$relativePath] = $bytes;
        return ['path' => $relativePath, 'size' => strlen($bytes), 'sha256' => hash('sha256', $bytes)];
    }

    public function readManifest(SandboxRunnerHandle $runnerHandle): array
    {
        [$runnerAddress, $sessionId] = $this->requireSession($runnerHandle);
        if (in_array($sessionId, $this->failingSaveSessionIds, true)) {
            throw new InternalErrorException('The save of session ' . $sessionId . ' failed (test)');
        }
        $manifestFiles = [];
        foreach ($this->filesBySessionId[$sessionId] as $path => $bytes) {
            $manifestFiles[] = ['path' => $path, 'size' => strlen($bytes), 'sha256' => hash('sha256', $bytes), 'mtime' => '2026-11-24T11:00:00Z', 'mode' => '0644'];
        }
        return ['files' => $manifestFiles, 'count' => count($manifestFiles), 'totalBytes' => 0];
    }

    public function releaseSession(SandboxRunnerHandle $runnerHandle): array
    {
        [$runnerAddress, $sessionId] = $this->requireSession($runnerHandle);
        unset($this->sessionIdsByAddress[$runnerAddress], $this->filesBySessionId[$sessionId]);
        return ['released' => true, 'durationMs' => 1];
    }

    /** The runner forgets the session (pod restarted) */
    public function dropSessionOf(string $runnerAddress): void
    {
        $sessionId = $this->sessionIdsByAddress[$runnerAddress] ?? null;
        unset($this->sessionIdsByAddress[$runnerAddress]);
        if ($sessionId !== null) {
            unset($this->filesBySessionId[$sessionId]);
        }
    }

    /**
     * @return array{0: string, 1: string} the runner address and session id of the handle
     */
    protected function requireSession(SandboxRunnerHandle $runnerHandle): array
    {
        $runnerAddress = $runnerHandle->getAddress();
        $sessionId = $runnerHandle->sandboxId;
        if (($this->sessionIdsByAddress[$runnerAddress] ?? null) !== $sessionId) {
            throw SandboxRunnerException::fromRunner(404, SandboxRunnerException::SESSION_NOT_FOUND, 'no such session');
        }
        return [$runnerAddress, $sessionId];
    }

    public function isSandboxEnabled(): bool
    {
        return $this->isSandboxEnabledForTest;
    }
}
